package stickerbottest

import (
	"context"
	"time"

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
	} else {
		out = r.addPayment(p, period, at)
	}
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

func (r *FakeRepo) RefundPayment(ctx context.Context, chargeID string, payer int64, period time.Duration) (stickerbot.Payment, error) {
	if err := r.before(ctx, "RefundPayment"); err != nil {
		return stickerbot.Payment{}, err
	}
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
	if err := r.after("RefundPayment"); err != nil {
		return stickerbot.Payment{}, err
	}
	return p, nil
}
