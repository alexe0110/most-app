package stickerbottest

import (
	"context"
	"time"

	"github.com/alexe0110/most-app/internal/platform/stars"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

func (r *FakeRepo) AddPayment(ctx context.Context, p stickerbot.Payment, period time.Duration, at time.Time) (stickerbot.Settlement, error) {
	if err := r.before(ctx, "AddPayment"); err != nil {
		return stickerbot.Settlement{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var out stickerbot.Settlement
	if existing, ok := r.PaymentsByCharge[p.ChargeID]; ok {
		if !existing.RefundedAt.IsZero() {
			return stickerbot.Settlement{}, stickerbot.ErrAlreadyRefunded
		}
		out.Payment = existing
		if existing.User != "" && !existing.Grant.IsZero() {
			out.ProUntil = r.SettingsByUser[existing.User].ProUntil
		}
		return out, nil // no effect whose answer Lose could lose
	}
	out = r.addPayment(p, period, at)
	if err := r.after("AddPayment"); err != nil {
		return stickerbot.Settlement{}, err
	}
	return out, nil
}

// addPayment records a new charge and grants its period like the Postgres
// GrantPro: from the later of at and the current end. r.mu is held.
func (r *FakeRepo) addPayment(p stickerbot.Payment, period time.Duration, at time.Time) stickerbot.Settlement {
	out := stickerbot.Settlement{Added: true}
	if period > 0 && p.User != "" {
		s := r.SettingsByUser[p.User]
		start := at
		if s.ProUntil.After(start) {
			start = s.ProUntil
		}
		s.ProUntil = start.Add(period)
		r.SettingsByUser[p.User] = s
		p.Grant = stickerbot.Grant{Start: start, End: s.ProUntil}
		out.ProUntil = s.ProUntil
	}
	r.PaymentsByCharge[p.ChargeID] = p
	r.paidAt[p.ChargeID] = at
	r.paidOrder = append(r.paidOrder, p.ChargeID)
	out.Payment = p
	return out
}

func (r *FakeRepo) Payment(ctx context.Context, chargeID string) (stickerbot.Payment, error) {
	if err := r.before(ctx, "Payment"); err != nil {
		return stickerbot.Payment{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.PaymentsByCharge[chargeID]
	if !ok {
		return stickerbot.Payment{}, stickerbot.ErrNotFound
	}
	if err := r.after("Payment"); err != nil {
		return stickerbot.Payment{}, err
	}
	return p, nil
}

func (r *FakeRepo) Payments(ctx context.Context, chargeIDs []string) ([]stickerbot.Payment, error) {
	if err := r.before(ctx, "Payments"); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var payments []stickerbot.Payment
	for _, id := range chargeIDs {
		if p, ok := r.PaymentsByCharge[id]; ok {
			payments = append(payments, p)
		}
	}
	if err := r.after("Payments"); err != nil {
		return nil, err
	}
	return payments, nil
}

// OpenPaymentCases counts the unrefunded payments recorded with an issue.
func (r *FakeRepo) OpenPaymentCases(ctx context.Context) (int, error) {
	if err := r.before(ctx, "OpenPaymentCases"); err != nil {
		return 0, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, p := range r.PaymentsByCharge {
		if p.Issue != "" && p.RefundedAt.IsZero() {
			n++
		}
	}
	return n, r.after("OpenPaymentCases")
}

// HasOpenPaymentCase finds one of them by its payer.
func (r *FakeRepo) HasOpenPaymentCase(ctx context.Context, tgUserID int64) (bool, error) {
	if err := r.before(ctx, "HasOpenPaymentCase"); err != nil {
		return false, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.PaymentsByCharge {
		if p.TgUserID == tgUserID && p.Issue != "" && p.RefundedAt.IsZero() {
			return true, r.after("HasOpenPaymentCase")
		}
	}
	return false, r.after("HasOpenPaymentCase")
}

func (r *FakeRepo) RefundPayment(ctx context.Context, chargeID string, payer int64, at time.Time) (stickerbot.Refund, error) {
	if err := r.before(ctx, "RefundPayment"); err != nil {
		return stickerbot.Refund{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.PaymentsByCharge[chargeID]
	if !ok {
		p = stickerbot.Payment{ChargeID: chargeID, TgUserID: payer, Currency: stars.Currency}
	}
	used, pending := r.used(chargeID)
	if !p.RefundedAt.IsZero() {
		return stickerbot.Refund{Payment: p, Used: used, Pending: pending}, stickerbot.ErrAlreadyRefunded
	}
	p.RefundedAt = at
	out := r.retract(p, at)
	out.Used, out.Pending = used, pending
	if err := r.after("RefundPayment"); err != nil {
		return stickerbot.Refund{}, err
	}
	return out, nil
}

// retract records the refunded charge with its grant cut at at and moves the
// user's later live grants and Pro end back by as much, like the Postgres
// RefundPayment. r.mu is held.
func (r *FakeRepo) retract(p stickerbot.Payment, at time.Time) stickerbot.Refund {
	stackedFrom := p.Grant.End
	end, shift := stickerbot.Retract(p.Grant, at)
	if !p.Grant.IsZero() {
		p.Grant.End = end
	}
	r.PaymentsByCharge[p.ChargeID] = p
	out := stickerbot.Refund{Payment: p}
	if p.User == "" {
		return out
	}
	s, ok := r.SettingsByUser[p.User]
	if shift > 0 {
		for id, later := range r.PaymentsByCharge {
			if later.User != p.User || id == p.ChargeID || !later.RefundedAt.IsZero() ||
				later.Grant.IsZero() || later.Grant.Start.Before(stackedFrom) {
				continue
			}
			later.Grant = stickerbot.Grant{Start: later.Grant.Start.Add(-shift), End: later.Grant.End.Add(-shift)}
			r.PaymentsByCharge[id] = later
		}
		if ok && !s.ProUntil.IsZero() {
			s.ProUntil = s.ProUntil.Add(-shift)
			r.SettingsByUser[p.User] = s
		}
	}
	out.ProUntil = s.ProUntil
	return out
}
