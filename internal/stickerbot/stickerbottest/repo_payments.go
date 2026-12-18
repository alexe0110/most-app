package stickerbottest

import (
	"context"
	"time"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

func (r *FakeRepo) AddPayment(ctx context.Context, p stickerbot.Payment, period time.Duration) (time.Time, bool, error) {
	if err := r.before(ctx, "AddPayment"); err != nil {
		return time.Time{}, false, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.SettingsByUser[p.User]
	if existing, ok := r.PaymentsByCharge[p.ChargeID]; ok {
		if !existing.RefundedAt.IsZero() {
			return time.Time{}, false, stickerbot.ErrAlreadyRefunded
		}
		if err := r.after("AddPayment"); err != nil {
			return time.Time{}, false, err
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
	if err := r.after("AddPayment"); err != nil {
		return time.Time{}, false, err
	}
	return s.ProUntil, true, nil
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
