package stickerbot

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Ports are the service's collaborators.
type Ports struct {
	Repo      Repo
	Files     Files
	Converter Converter
	Sets      Sets
	Payments  Payments
}

// Service holds the use cases of Most Stickers.
type Service struct {
	repo  Repo
	files Files
	conv  Converter
	sets  Sets
	pay   Payments

	bot    string // the bot's username: set names must end in _by_<bot>
	titles Titles
	now    func() time.Time
	log    *slog.Logger
	locks  *userLocks
	// images holds a slot per image between download and conversion.
	images chan struct{}
}

// Option tunes a Service.
type Option func(*Service)

// WithClock replaces time.Now, for tests.
func WithClock(now func() time.Time) Option { return func(s *Service) { s.now = now } }

// WithLogger sets the logger; the default discards.
func WithLogger(log *slog.Logger) Option { return func(s *Service) { s.log = log } }

// Titles are the default pack titles; they are user-facing text, so the
// inbound adapter owns them and main passes them in.
type Titles struct {
	Stickers string
	Mosaic   string
}

// NewService builds the service. botUsername is the bot's @username.
func NewService(p Ports, botUsername string, titles Titles, opts ...Option) *Service {
	s := &Service{
		repo: p.Repo, files: p.Files, conv: p.Converter, sets: p.Sets, pay: p.Payments,
		bot:    strings.TrimPrefix(botUsername, "@"),
		titles: titles,
		now:    time.Now,
		log:    slog.New(slog.DiscardHandler),
		locks:  newUserLocks(),
		images: make(chan struct{}, maxImageJobs),
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// BotUsername is the bot's username without the @.
func (s *Service) BotUsername() string { return s.bot }

// setName makes a fresh set name: a letter for the kind, random hex and the
// required _by_<bot> suffix. Random, so a name says nothing about the user.
func (s *Service) setName(kind Kind) string {
	var raw [6]byte
	_, _ = rand.Read(raw[:]) // never fails on supported platforms
	prefix := "s"
	if kind == KindMosaic {
		prefix = "e"
	}
	return prefix + hex.EncodeToString(raw[:]) + "_by_" + s.bot
}

// createAttempts bounds the retries on a taken name; with 48 random bits a
// second collision means something else is wrong.
const createAttempts = 3

// createSet creates a Telegram set under a fresh name and returns the name.
func (s *Service) createSet(ctx context.Context, set NewSet) (string, error) {
	for range createAttempts {
		set.Name = s.setName(set.Kind)
		err := s.sets.Create(ctx, set)
		if errors.Is(err, ErrNameTaken) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("create sticker set: %w", err)
		}
		return set.Name, nil
	}
	return "", fmt.Errorf("create sticker set: %w", ErrNameTaken)
}

// packTitle is the title Telegram shows: on the free plan it ends with the bot's
// @username, which is how other people find the bot; the base is cut to fit.
func (s *Service) packTitle(base string, pro bool) string {
	if pro {
		return fitTitle(base, MaxTitleLen)
	}
	suffix := " @" + s.bot
	return fitTitle(base, MaxTitleLen-len([]rune(suffix))) + suffix
}

// fitTitle cuts title to n characters, keeping the " N" counter of a
// continued pack, so "Коты 2" never shortens to a second "Коты".
func fitTitle(title string, n int) string {
	head, counter := splitCounter(title)
	if counter == 0 {
		return truncateRunes(title, n)
	}
	tail := " " + strconv.Itoa(counter)
	return truncateRunes(head, n-len(tail)) + tail
}

// splitCounter splits "Коты 3" into "Коты" and 3; counter 0 means none.
func splitCounter(title string) (string, int) {
	if i := strings.LastIndexByte(title, ' '); i > 0 {
		if n, err := strconv.Atoi(title[i+1:]); err == nil && n > 0 {
			return title[:i], n
		}
	}
	return title, 0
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
	return strings.TrimSuffix(title, " @"+s.bot)
}

// nextTitle names the pack that continues a full one: "Коты" → "Коты 2",
// "Коты 2" → "Коты 3".
func nextTitle(title string) string {
	head, n := splitCounter(title)
	if n == 0 {
		return title + " 2"
	}
	return head + " " + strconv.Itoa(n+1)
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
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("wait for user lock: %w", err)
	}
	l.mu.Lock()
	ul := l.m[user]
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

// maxImageJobs bounds the images held in memory at once. Telegram runs every
// update in its own goroutine, and a file may be up to 20 MB before decoding,
// so without a bound a burst of users would spend memory without limit.
const maxImageJobs = 4

// download takes an image slot and downloads the file. The slot bounds the
// source file and its decoding, the bulk of the memory; the derived bytes
// (a sticker of at most 512 KB, 100×100 tiles) live outside it. The caller
// defers release and also calls it right after the conversion, before talking
// to Telegram or the database; release is idempotent, so the deferred call
// returns the slot if the conversion panics.
func (s *Service) download(ctx context.Context, fileID string) (data []byte, release func(), err error) {
	select {
	case s.images <- struct{}{}:
	case <-ctx.Done():
		return nil, nil, fmt.Errorf("wait for image slot: %w", ctx.Err())
	}
	release = sync.OnceFunc(func() { <-s.images })
	data, err = s.files.Download(ctx, fileID)
	if err != nil {
		release()
		return nil, nil, fmt.Errorf("download image: %w", err)
	}
	return data, release, nil
}

// ShortTitle is a pack title without the free plan's @bot suffix, for messages.
func (s *Service) ShortTitle(title string) string { return s.baseTitle(title) }
