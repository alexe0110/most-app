package stickerbottest

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

// FakeRepo is an in-memory stickerbot.Repo and stickerbot.Feedback with the
// same rules as the Postgres ones: one current sticker pack per user, mosaics
// are paid for by attempts and soft-deleted packs still count, payments are
// idempotent by charge id, deleting a user drops their attempts, events and
// support links. Its Script scripts every method by its name.
type FakeRepo struct {
	Script
	mu               sync.Mutex // guards every field below; fakes are used by parallel tests
	seq              int
	packs            []packRow
	SettingsByUser   map[stickerbot.UserID]stickerbot.Settings
	PaymentsByCharge map[string]stickerbot.Payment
	// paidAt and paidOrder are when and in what order charges were recorded.
	paidAt    map[string]time.Time
	paidOrder []string
	uses      []UseEntry // oldest first
	// Events are the recorded product events; a test may put in more.
	Events []EventEntry
	// Feedbacks are the recorded support requests.
	Feedbacks []FeedbackEntry
	// TgUsers maps users to their Telegram ids, for the methods that return one.
	// Only a user in it can reserve a mosaic.
	TgUsers map[stickerbot.UserID]int64
	// Now stamps created packs and support requests; tests move it with the
	// service clock.
	Now func() time.Time
}

type packRow struct {
	stickerbot.Pack
	deleted bool
}

var _ stickerbot.Repo = (*FakeRepo)(nil)

// NewFakeRepo returns an empty repository whose clock is now.
func NewFakeRepo(now func() time.Time) *FakeRepo {
	return &FakeRepo{
		SettingsByUser:   map[stickerbot.UserID]stickerbot.Settings{},
		PaymentsByCharge: map[string]stickerbot.Payment{},
		paidAt:           map[string]time.Time{},
		TgUsers:          map[stickerbot.UserID]int64{},
		Now:              now,
	}
}

func (r *FakeRepo) Ready(ctx context.Context) error { return r.before(ctx, "Ready") }

// Live lists the user's live packs, oldest first, for assertions.
func (r *FakeRepo) Live(user stickerbot.UserID) []stickerbot.Pack {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []stickerbot.Pack
	for _, p := range r.packs {
		if p.User == user && !p.deleted {
			out = append(out, p.Pack)
		}
	}
	return out
}

func (r *FakeRepo) find(user stickerbot.UserID, match func(stickerbot.Pack) bool) (*packRow, error) {
	for i := range r.packs {
		p := &r.packs[i]
		if p.User == user && !p.deleted && match(p.Pack) {
			return p, nil
		}
	}
	return nil, stickerbot.ErrNotFound
}

func (r *FakeRepo) CurrentPack(ctx context.Context, user stickerbot.UserID) (stickerbot.Pack, error) {
	if err := r.before(ctx, "CurrentPack"); err != nil {
		return stickerbot.Pack{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	p, err := r.find(user, func(p stickerbot.Pack) bool { return p.Current })
	if err != nil {
		return stickerbot.Pack{}, err
	}
	if err := r.after("CurrentPack"); err != nil {
		return stickerbot.Pack{}, err
	}
	return p.Pack, nil
}

func (r *FakeRepo) Packs(ctx context.Context, user stickerbot.UserID, kind stickerbot.Kind, limit, offset int) ([]stickerbot.Pack, error) {
	if err := r.before(ctx, "Packs"); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.ofKind(user, kind)
	slices.SortFunc(out, func(a, b stickerbot.Pack) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(b.ID, a.ID))
	})
	out = out[min(offset, len(out)):]
	if err := r.after("Packs"); err != nil {
		return nil, err
	}
	return out[:min(limit, len(out))], nil
}

func (r *FakeRepo) CountPacks(ctx context.Context, user stickerbot.UserID, kind stickerbot.Kind) (int, error) {
	if err := r.before(ctx, "CountPacks"); err != nil {
		return 0, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.after("CountPacks"); err != nil {
		return 0, err
	}
	return len(r.ofKind(user, kind)), nil
}

// ofKind is the packs that Packs and CountPacks see; the caller holds mu.
func (r *FakeRepo) ofKind(user stickerbot.UserID, kind stickerbot.Kind) []stickerbot.Pack {
	var out []stickerbot.Pack
	for _, p := range r.packs {
		if p.User == user && p.Kind == kind && !p.Current && !p.deleted {
			out = append(out, p.Pack)
		}
	}
	return out
}

func (r *FakeRepo) Pack(ctx context.Context, user stickerbot.UserID, id stickerbot.PackID) (stickerbot.Pack, error) {
	if err := r.before(ctx, "Pack"); err != nil {
		return stickerbot.Pack{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	p, err := r.find(user, func(p stickerbot.Pack) bool { return p.ID == id })
	if err != nil {
		return stickerbot.Pack{}, err
	}
	if err := r.after("Pack"); err != nil {
		return stickerbot.Pack{}, err
	}
	return p.Pack, nil
}

func (r *FakeRepo) PackByName(ctx context.Context, user stickerbot.UserID, name string) (stickerbot.Pack, error) {
	if err := r.before(ctx, "PackByName"); err != nil {
		return stickerbot.Pack{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	p, err := r.find(user, func(p stickerbot.Pack) bool { return p.Name == name })
	if err != nil {
		return stickerbot.Pack{}, err
	}
	if err := r.after("PackByName"); err != nil {
		return stickerbot.Pack{}, err
	}
	return p.Pack, nil
}

func (r *FakeRepo) CreatePack(ctx context.Context, np stickerbot.NewPack) (stickerbot.Pack, error) {
	if err := r.before(ctx, "CreatePack"); err != nil {
		return stickerbot.Pack{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var use *UseEntry
	if np.Use != "" {
		if use = r.reserved(np.Use); use == nil || use.User != np.User {
			return stickerbot.Pack{}, stickerbot.ErrUseGone
		}
	}
	for _, p := range r.packs {
		if p.Name == np.Name {
			return stickerbot.Pack{}, fmt.Errorf("duplicate pack name %q", np.Name)
		}
	}
	var replaced *packRow
	if np.Replaces != "" {
		// A pack already forgotten stays so, as in Postgres: no error.
		replaced, _ = r.find(np.User, func(p stickerbot.Pack) bool { return p.ID == np.Replaces })
	}
	r.seq++
	p := stickerbot.Pack{
		ID: stickerbot.PackID(fmt.Sprintf("pack-%d", r.seq)), User: np.User, Kind: np.Kind,
		Name: np.Name, Title: np.Title, Count: np.Count, Grid: np.Grid, CreatedAt: r.Now(),
	}
	if np.Kind == stickerbot.KindStickers {
		for i := range r.packs {
			if r.packs[i].User == np.User {
				r.packs[i].Current = false
			}
		}
		p.Current = true
		s := r.SettingsByUser[np.User]
		s.NextTitle = ""
		r.SettingsByUser[np.User] = s
	}
	if replaced != nil {
		replaced.deleted, replaced.Current = true, false
	}
	r.packs = append(r.packs, packRow{Pack: p})
	if use != nil {
		use.Status, use.Pack = UseCommitted, p.ID
	}
	if err := r.after("CreatePack"); err != nil {
		return stickerbot.Pack{}, err
	}
	return p, nil
}

func (r *FakeRepo) SetPackCount(ctx context.Context, user stickerbot.UserID, id stickerbot.PackID, n int) error {
	if err := r.before(ctx, "SetPackCount"); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	p, err := r.find(user, func(p stickerbot.Pack) bool { return p.ID == id })
	if err != nil {
		return err
	}
	p.Count = n
	return r.after("SetPackCount")
}

func (r *FakeRepo) SetPackTitle(ctx context.Context, user stickerbot.UserID, id stickerbot.PackID, title string) error {
	if err := r.before(ctx, "SetPackTitle"); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	p, err := r.find(user, func(p stickerbot.Pack) bool { return p.ID == id })
	if err != nil {
		return err
	}
	p.Title = title
	return r.after("SetPackTitle")
}

func (r *FakeRepo) OtherStickerTitles(ctx context.Context, user stickerbot.UserID, id stickerbot.PackID) ([]string, error) {
	if err := r.before(ctx, "OtherStickerTitles"); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, p := range r.packs {
		if p.User == user && p.Kind == stickerbot.KindStickers && p.ID != id && !slices.Contains(out, p.Title) {
			out = append(out, p.Title)
		}
	}
	return out, r.after("OtherStickerTitles")
}

func (r *FakeRepo) SetCurrentPack(ctx context.Context, user stickerbot.UserID, id stickerbot.PackID) error {
	if err := r.before(ctx, "SetCurrentPack"); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	target, err := r.find(user, func(p stickerbot.Pack) bool {
		return p.ID == id && p.Kind == stickerbot.KindStickers
	})
	if err != nil {
		return err
	}
	for i := range r.packs {
		if r.packs[i].User == user {
			r.packs[i].Current = false
		}
	}
	target.Current = true
	s := r.SettingsByUser[user]
	s.NextTitle = ""
	r.SettingsByUser[user] = s
	return r.after("SetCurrentPack")
}

func (r *FakeRepo) DeletePack(ctx context.Context, user stickerbot.UserID, id stickerbot.PackID) error {
	if err := r.before(ctx, "DeletePack"); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	p, err := r.find(user, func(p stickerbot.Pack) bool { return p.ID == id })
	if err != nil {
		return err
	}
	p.deleted, p.Current = true, false
	return r.after("DeletePack")
}

func (r *FakeRepo) Settings(ctx context.Context, user stickerbot.UserID) (stickerbot.Settings, error) {
	if err := r.before(ctx, "Settings"); err != nil {
		return stickerbot.Settings{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.after("Settings"); err != nil {
		return stickerbot.Settings{}, err
	}
	return r.SettingsByUser[user], nil
}

func (r *FakeRepo) SetNextTitle(ctx context.Context, user stickerbot.UserID, title string) error {
	if err := r.before(ctx, "SetNextTitle"); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.SettingsByUser[user]
	s.NextTitle = title
	r.SettingsByUser[user] = s
	return r.after("SetNextTitle")
}

func (r *FakeRepo) DeleteUserData(ctx context.Context, user stickerbot.UserID) error {
	if err := r.before(ctx, "DeleteUserData"); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	kept := r.packs[:0]
	for _, p := range r.packs {
		if p.User != user {
			kept = append(kept, p)
		}
	}
	r.packs = kept
	delete(r.SettingsByUser, user)
	delete(r.TgUsers, user)
	for id, p := range r.PaymentsByCharge {
		if p.User == user {
			p.User = ""
			r.PaymentsByCharge[id] = p
		}
	}
	// The rest goes with the user (on delete cascade).
	r.uses = slices.DeleteFunc(r.uses, func(u UseEntry) bool { return u.User == user })
	r.Events = slices.DeleteFunc(r.Events, func(e EventEntry) bool { return e.User == user })
	r.Feedbacks = slices.DeleteFunc(r.Feedbacks, func(f FeedbackEntry) bool { return f.Record.User == user })
	return r.after("DeleteUserData")
}

// PackNames lists every pack name ever stored, sorted, for assertions.
func (r *FakeRepo) PackNames() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, 0, len(r.packs))
	for _, p := range r.packs {
		out = append(out, p.Name)
	}
	sort.Strings(out)
	return out
}
