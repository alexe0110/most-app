package stickerbot

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/alexe0110/most-app/internal/platform/admission"
)

// BotName identifies this bot in its order references and in the intake
// lock. Changing it makes the bot refuse its earlier invoices and lets the old
// and new versions take updates together during the deploy.
const BotName = "stickers"

// Ports are the service's collaborators.
type Ports struct {
	Media     *admission.Budget
	Repo      Repo
	Files     Files
	Converter Converter
	Sets      Sets
	Payments  Payments
	Feedback  Feedback
}

// Service holds the use cases of Most Stickers.
type Service struct {
	repo     Repo
	files    Files
	conv     Converter
	sets     Sets
	pay      Payments
	feedback Feedback

	bot    string // the bot's username: set names must end in _by_<bot>
	titles Titles
	now    func() time.Time
	log    *slog.Logger
	locks  *userLocks
	// batches is each user's line for AddBatch. It is taken before locks and
	// never while holding them: a batch takes locks for each of its images.
	batches *userLocks
	media   *admission.Budget
	// mosaicSales offers mosaics by the piece and lets their invoices be charged.
	// What is bought already does not depend on it.
	mosaicSales bool
}

// Option tunes a Service.
type Option func(*Service)

// WithClock replaces time.Now, for tests.
func WithClock(now func() time.Time) Option { return func(s *Service) { s.now = now } }

// WithLogger sets the logger; the default discards.
func WithLogger(log *slog.Logger) Option { return func(s *Service) { s.log = log } }

// WithMosaicSales sells mosaics by the piece; the default sells only Pro.
func WithMosaicSales(on bool) Option { return func(s *Service) { s.mosaicSales = on } }

// Titles are the default pack titles; they are user-facing text, so the
// inbound adapter owns them and main passes them in.
type Titles struct {
	Stickers string
	Mosaic   string
}

// NewService builds the service. botUsername is the bot's @username.
func NewService(p Ports, botUsername string, titles Titles, opts ...Option) *Service {
	s := &Service{
		repo: p.Repo, files: p.Files, conv: p.Converter, sets: p.Sets, pay: p.Payments, feedback: p.Feedback,
		bot:     strings.TrimPrefix(botUsername, "@"),
		titles:  titles,
		now:     time.Now,
		log:     slog.New(slog.DiscardHandler),
		locks:   newUserLocks(),
		batches: newUserLocks(),
		media:   p.Media,
	}
	for _, o := range opts {
		o(s)
	}
	if s.media == nil {
		s.media = admission.New(admission.DefaultSlots, s.log, s.now)
	}
	return s
}

// BotUsername is the bot's username without the @.
func (s *Service) BotUsername() string { return s.bot }

// packTitle is the title Telegram shows: on the free plan it ends with the bot's
// @username, which is how other people find the bot; the base is cut to fit.
func (s *Service) packTitle(base string, pro bool) string {
	room := s.titleRoom(pro)
	title := fitTitle(base, room.Chars)
	if room.Attributed {
		title += s.attribution()
	}
	return title
}

// attribution is how a title ends on the free plan.
func (s *Service) attribution() string { return " @" + s.bot }

// titleRoom is the room packTitle leaves for the base.
func (s *Service) titleRoom(pro bool) TitleRoom {
	if pro {
		return TitleRoom{Chars: MaxTitleLen}
	}
	return TitleRoom{Chars: MaxTitleLen - len([]rune(s.attribution())), Attributed: true}
}

// TitleRoom tells how much of a pack title is the user's on their plan now.
func (s *Service) TitleRoom(ctx context.Context, u User) (TitleRoom, error) {
	pro, err := s.hasPro(ctx, u)
	if err != nil {
		return TitleRoom{}, err
	}
	return s.titleRoom(pro), nil
}

func (s *Service) hasPro(ctx context.Context, u User) (bool, error) {
	settings, err := s.repo.Settings(ctx, u.ID)
	if err != nil {
		return false, fmt.Errorf("settings: %w", err)
	}
	return settings.Pro(s.now()), nil
}

// fitTitle preserves the spelling of a trailing number when trimming a title,
// including a user-supplied year or number with leading zeroes.
func fitTitle(title string, n int) string {
	if len([]rune(title)) <= n {
		return title
	}
	if i := strings.LastIndexByte(title, ' '); i > 0 {
		tail := title[i:]
		if len(tail) < n && strings.Trim(tail[1:], "0123456789") == "" {
			return fitTitle(title[:i], n-len(tail)) + tail
		}
	}
	return truncateRunes(title, n)
}

// CleanTitle validates a title the user typed: one line, 1 to MaxTitleLen
// characters after trimming; ErrBadTitle otherwise.
func CleanTitle(title string) (string, error) {
	title = strings.Join(strings.Fields(title), " ")
	if title == "" || len([]rune(title)) > MaxTitleLen {
		return "", ErrBadTitle
	}
	return title, nil
}

// baseTitle undoes packTitle's suffix.
func (s *Service) baseTitle(title string) string {
	return strings.TrimSuffix(title, s.attribution())
}

// nextTitle increments only a counter the bot put itself (generatedCounter).
// A number supplied by the user is a part of the title.
func nextTitle(title string, counted bool) string {
	if counted {
		if i := strings.LastIndexByte(title, ' '); i > 0 {
			if n, err := strconv.Atoi(title[i+1:]); err == nil && n >= 2 && n < math.MaxInt {
				return title[:i] + " " + strconv.Itoa(n+1)
			}
		}
	}
	return title + " 2"
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n]))
}

// userLocks serializes the use cases of one user: two images sent at once must
// not both create a new pack. An entry lives only while someone holds or waits
// for it, so the map holds no state between requests.
type userLocks struct {
	mu sync.Mutex
	m  map[UserID]*userLock
}

type userLock struct {
	ch   chan struct{}
	refs int
}

func newUserLocks() *userLocks { return &userLocks{m: map[UserID]*userLock{}} }

// lock waits for the user's turn or for ctx; the returned func releases it.
func (l *userLocks) lock(ctx context.Context, user UserID) (func(), error) {
	return l.lockLine(ctx, user, math.MaxInt)
}

// lockLine is lock for a line of at most limit, the holder included: beyond
// that it is ErrBatchQueue at once.
func (l *userLocks) lockLine(ctx context.Context, user UserID, limit int) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("wait for user lock: %w", err)
	}
	l.mu.Lock()
	ul := l.m[user]
	if ul != nil && ul.refs >= limit {
		l.mu.Unlock()
		return nil, ErrBatchQueue
	}
	if ul == nil {
		ul = &userLock{ch: make(chan struct{}, 1)}
		l.m[user] = ul
	}
	ul.refs++
	l.mu.Unlock()

	select {
	case ul.ch <- struct{}{}:
		return func() {
			<-ul.ch
			l.release(user, ul)
		}, nil
	case <-ctx.Done():
		l.release(user, ul)
		return nil, fmt.Errorf("wait for user lock: %w", ctx.Err())
	}
}

func (l *userLocks) release(user UserID, ul *userLock) {
	l.mu.Lock()
	defer l.mu.Unlock()
	ul.refs--
	if ul.refs == 0 {
		delete(l.m, user)
	}
}

// ShortTitle is a pack title without the free plan's @bot suffix, for messages.
func (s *Service) ShortTitle(title string) string { return s.baseTitle(title) }
