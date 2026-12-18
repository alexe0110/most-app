package stickerbottest

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

// FakeRepo is an in-memory stickerbot.Repo with the same rules as the
// Postgres one: one current sticker pack per user, soft-deleted packs still
// count toward the mosaic quota, payments are idempotent by charge id.
type FakeRepo struct {
	mu               sync.Mutex // guards every field; fakes are used by parallel tests
	seq              int
	packs            []packRow
	SettingsByUser   map[stickerbot.UserID]stickerbot.Settings
	PaymentsByCharge map[string]stickerbot.Payment
	// Now stamps created packs; tests move it with the service clock.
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
		Now:              now,
	}
}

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

func (r *FakeRepo) CurrentPack(_ context.Context, user stickerbot.UserID) (stickerbot.Pack, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, err := r.find(user, func(p stickerbot.Pack) bool { return p.Current })
	if err != nil {
		return stickerbot.Pack{}, err
	}
	return p.Pack, nil
}

func (r *FakeRepo) Packs(_ context.Context, user stickerbot.UserID, limit int) ([]stickerbot.Pack, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []stickerbot.Pack
	for i := len(r.packs) - 1; i >= 0 && len(out) < limit; i-- {
		if p := r.packs[i]; p.User == user && !p.deleted {
			out = append(out, p.Pack)
		}
	}
	return out, nil
}

func (r *FakeRepo) Pack(_ context.Context, user stickerbot.UserID, id stickerbot.PackID) (stickerbot.Pack, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, err := r.find(user, func(p stickerbot.Pack) bool { return p.ID == id })
	if err != nil {
		return stickerbot.Pack{}, err
	}
	return p.Pack, nil
}

func (r *FakeRepo) PackByName(_ context.Context, user stickerbot.UserID, name string) (stickerbot.Pack, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, err := r.find(user, func(p stickerbot.Pack) bool { return p.Name == name })
	if err != nil {
		return stickerbot.Pack{}, err
	}
	return p.Pack, nil
}

func (r *FakeRepo) CreatePack(_ context.Context, np stickerbot.NewPack) (stickerbot.Pack, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.packs {
		if p.Name == np.Name {
			return stickerbot.Pack{}, fmt.Errorf("duplicate pack name %q", np.Name)
		}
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
	r.packs = append(r.packs, packRow{Pack: p})
	return p, nil
}

func (r *FakeRepo) SetPackCount(_ context.Context, user stickerbot.UserID, id stickerbot.PackID, n int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, err := r.find(user, func(p stickerbot.Pack) bool { return p.ID == id })
	if err != nil {
		return err
	}
	p.Count = n
	return nil
}

func (r *FakeRepo) SetCurrentPack(_ context.Context, user stickerbot.UserID, id stickerbot.PackID) error {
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
	return nil
}

func (r *FakeRepo) DeletePack(_ context.Context, user stickerbot.UserID, id stickerbot.PackID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, err := r.find(user, func(p stickerbot.Pack) bool { return p.ID == id })
	if err != nil {
		return err
	}
	p.deleted, p.Current = true, false
	return nil
}

func (r *FakeRepo) MosaicsSince(_ context.Context, user stickerbot.UserID, t time.Time) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, p := range r.packs {
		if p.User == user && p.Kind == stickerbot.KindMosaic && !p.CreatedAt.Before(t) {
			n++
		}
	}
	return n, nil
}

func (r *FakeRepo) Settings(_ context.Context, user stickerbot.UserID) (stickerbot.Settings, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.SettingsByUser[user], nil
}

func (r *FakeRepo) SetNextTitle(_ context.Context, user stickerbot.UserID, title string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.SettingsByUser[user]
	s.NextTitle = title
	r.SettingsByUser[user] = s
	return nil
}

func (r *FakeRepo) AddPayment(_ context.Context, p stickerbot.Payment, period time.Duration) (time.Time, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.SettingsByUser[p.User]
	if existing, ok := r.PaymentsByCharge[p.ChargeID]; ok {
		if !existing.RefundedAt.IsZero() {
			return time.Time{}, false, stickerbot.ErrAlreadyRefunded
		}
		return s.ProUntil, false, nil
	}
	r.PaymentsByCharge[p.ChargeID] = p
	from := r.Now()
	if s.ProUntil.After(from) {
		from = s.ProUntil
	}
	s.ProUntil = from.Add(period)
	r.SettingsByUser[p.User] = s
	return s.ProUntil, true, nil
}

func (r *FakeRepo) Payment(_ context.Context, chargeID string) (stickerbot.Payment, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.PaymentsByCharge[chargeID]
	if !ok {
		return stickerbot.Payment{}, stickerbot.ErrNotFound
	}
	return p, nil
}

func (r *FakeRepo) Payments(_ context.Context, chargeIDs []string) ([]stickerbot.Payment, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var payments []stickerbot.Payment
	for _, id := range chargeIDs {
		if p, ok := r.PaymentsByCharge[id]; ok {
			payments = append(payments, p)
		}
	}
	return payments, nil
}

func (r *FakeRepo) RefundPayment(_ context.Context, chargeID string, payer int64, period time.Duration) (stickerbot.Payment, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.PaymentsByCharge[chargeID]
	if !ok {
		p = stickerbot.Payment{ChargeID: chargeID, TgUserID: payer, Currency: stickerbot.StarsCurrency}
	}
	if !p.RefundedAt.IsZero() {
		return p, stickerbot.ErrAlreadyRefunded
	}
	p.RefundedAt = r.Now()
	r.PaymentsByCharge[chargeID] = p
	if p.User != "" {
		s := r.SettingsByUser[p.User]
		s.ProUntil = s.ProUntil.Add(-period)
		r.SettingsByUser[p.User] = s
	}
	return p, nil
}

func (r *FakeRepo) DeleteUserData(_ context.Context, user stickerbot.UserID) error {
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
	for id, p := range r.PaymentsByCharge {
		if p.User == user {
			p.User = ""
			r.PaymentsByCharge[id] = p
		}
	}
	return nil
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
