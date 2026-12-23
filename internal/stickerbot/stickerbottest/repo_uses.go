package stickerbottest

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

// UseStatus is where an attempt to make a mosaic stands.
type UseStatus string

// Statuses of an attempt, as in stickers.mosaic_uses.
const (
	UseReserved  UseStatus = "reserved"
	UseCommitted UseStatus = "committed"
	UseReleased  UseStatus = "released"
)

// UseEntry is a recorded attempt to make a mosaic.
type UseEntry struct {
	stickerbot.NewUse
	Source   stickerbot.UseSource
	ChargeID string // of the purchase it takes from, if paid
	Status   UseStatus
	Pack     stickerbot.PackID // once committed
}

// EventEntry is a recorded product event.
type EventEntry struct {
	User  stickerbot.UserID
	Name  stickerbot.EventName
	Props stickerbot.EventProps
	At    time.Time
}

// Uses lists the user's attempts, oldest first, for assertions.
func (r *FakeRepo) Uses(user stickerbot.UserID) []UseEntry {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(r.uses), func(u UseEntry) bool { return u.User != user })
}

// SeedMosaic stores a mosaic pack made before attempts were recorded.
func (r *FakeRepo) SeedMosaic(user stickerbot.UserID, at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seq++
	id := fmt.Sprintf("pack-%d", r.seq)
	r.packs = append(r.packs, packRow{Pack: stickerbot.Pack{
		ID: stickerbot.PackID(id), User: user, Kind: stickerbot.KindMosaic, Name: id + "_by_bot", CreatedAt: at,
	}})
}

// reserved finds an unsettled attempt, nil if none. r.mu is held.
func (r *FakeRepo) reserved(id stickerbot.UseID) *UseEntry {
	i := slices.IndexFunc(r.uses, func(u UseEntry) bool { return u.ID == id && u.Status == UseReserved })
	if i < 0 {
		return nil
	}
	return &r.uses[i]
}

func (r *FakeRepo) Allowance(ctx context.Context, user stickerbot.UserID, at time.Time) (stickerbot.Allowance, error) {
	if err := r.before(ctx, "Allowance"); err != nil {
		return stickerbot.Allowance{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.allowance(user, at), r.after("Allowance")
}

// allowance counts like the Postgres queries. r.mu is held.
func (r *FakeRepo) allowance(user stickerbot.UserID, at time.Time) stickerbot.Allowance {
	out := stickerbot.Allowance{ProUntil: r.SettingsByUser[user].ProUntil}
	since := at.Add(-stickerbot.FreeWindow)
	made := map[stickerbot.PackID]bool{} // packs with an attempt
	for _, u := range r.uses {
		if u.User != user || u.Status == UseReleased {
			continue
		}
		made[u.Pack] = true
		if u.Status == UseReserved {
			out.Pending++
		}
		if u.Source == stickerbot.UseFree && !u.At.Before(since) {
			out.FreeUsed++
		}
	}
	for _, p := range r.packs {
		if p.User == user && p.Kind == stickerbot.KindMosaic && !made[p.ID] && !p.CreatedAt.Before(since) {
			out.FreeUsed++
		}
	}
	for _, id := range r.paidOrder {
		p := r.PaymentsByCharge[id]
		used, pending := r.used(id)
		if left := p.Units - used - pending; p.User == user && p.RefundedAt.IsZero() && left > 0 {
			out.Lots = append(out.Lots, stickerbot.Lot{ChargeID: id, Left: left})
		}
	}
	return out
}

// used counts the units of a purchase that made a mosaic and those held by an
// unsettled attempt. r.mu is held.
func (r *FakeRepo) used(chargeID string) (made, pending int) {
	for _, u := range r.uses {
		switch {
		case u.Source != stickerbot.UsePaid || u.ChargeID != chargeID:
		case u.Status == UseCommitted:
			made++
		case u.Status == UseReserved:
			pending++
		}
	}
	return made, pending
}

func (r *FakeRepo) ReserveUse(ctx context.Context, u stickerbot.NewUse) error {
	if err := r.before(ctx, "ReserveUse"); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.TgUsers[u.User]; !ok {
		return stickerbot.ErrNotFound
	}
	source, charge, err := r.allowance(u.User, u.At).Choose(u.At, u.Shown)
	if err != nil {
		return err
	}
	r.uses = append(r.uses, UseEntry{NewUse: u, Source: source, ChargeID: charge, Status: UseReserved})
	return r.after("ReserveUse")
}

func (r *FakeRepo) ReleaseUse(ctx context.Context, id stickerbot.UseID) (bool, error) {
	if err := r.before(ctx, "ReleaseUse"); err != nil {
		return false, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	u := r.reserved(id)
	if u == nil {
		return false, nil // no effect whose answer Lose could lose
	}
	u.Status = UseReleased
	if err := r.after("ReleaseUse"); err != nil {
		return false, err
	}
	return true, nil
}

func (r *FakeRepo) StaleUses(ctx context.Context, t time.Time, after stickerbot.StaleUse, limit int) ([]stickerbot.StaleUse, error) {
	if err := r.before(ctx, "StaleUses"); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	byPlace := func(a, b stickerbot.StaleUse) int { return cmp.Or(a.At.Compare(b.At), cmp.Compare(a.ID, b.ID)) }
	var out []stickerbot.StaleUse
	for _, u := range r.uses {
		use := stickerbot.StaleUse{
			ID: u.ID, User: stickerbot.User{ID: u.User, TgID: r.TgUsers[u.User]}, Set: u.Set, Grid: u.Grid, At: u.At,
		}
		if u.Status == UseReserved && u.At.Before(t) && byPlace(use, after) > 0 {
			out = append(out, use)
		}
	}
	slices.SortFunc(out, byPlace)
	return out[:min(limit, len(out))], r.after("StaleUses")
}

func (r *FakeRepo) RecordEvent(ctx context.Context, e stickerbot.Event) error {
	if err := r.before(ctx, "RecordEvent"); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Events = append(r.Events, EventEntry{User: e.User, Name: e.Name, Props: e.Props, At: r.Now()})
	return r.after("RecordEvent")
}

func (r *FakeRepo) DeleteEventsBefore(ctx context.Context, t time.Time) error {
	if err := r.before(ctx, "DeleteEventsBefore"); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Events = slices.DeleteFunc(r.Events, func(e EventEntry) bool { return e.At.Before(t) })
	return r.after("DeleteEventsBefore")
}
