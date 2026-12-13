package stickerbot

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// CompletePayment records a successful Stars payment and extends Pro. Telegram
// may deliver the same payment twice; the second time changes nothing.
func (s *Service) CompletePayment(ctx context.Context, p Payment) (time.Time, error) {
	if err := CheckOrder(p.Payload, p.Currency, p.Amount); err != nil {
		// Telegram charged a different amount than offered: record nothing,
		// the admin refunds it by charge id from the log.
		return time.Time{}, err
	}
	until, added, err := s.repo.AddPayment(ctx, p, ProPeriod)
	if err != nil {
		return time.Time{}, fmt.Errorf("record payment: %w", err)
	}
	if !added {
		s.log.InfoContext(ctx, "payment delivered again")
	}
	return until, nil
}

// Refund returns a payment's Stars and takes its period off the payer's Pro.
// Only the bot's admin may call it; the adapter checks that. A charge the bot
// never recorded (the database failed, or the order did not match) is refunded
// to payer, the payer's Telegram id from the log; payer 0 means "look it up".
func (s *Service) Refund(ctx context.Context, chargeID string, payer int64) (Payment, error) {
	p, err := s.repo.Payment(ctx, chargeID)
	if errors.Is(err, ErrNotFound) && payer != 0 {
		return s.refundUnrecorded(ctx, chargeID, payer)
	}
	if err != nil {
		return Payment{}, fmt.Errorf("payment: %w", err)
	}
	if !p.RefundedAt.IsZero() {
		return p, ErrAlreadyRefunded
	}
	err = s.pay.Refund(ctx, p.TgUserID, chargeID)
	if err != nil && !errors.Is(err, ErrAlreadyRefunded) {
		return p, fmt.Errorf("refund stars: %w", err)
	}
	// Refunded in Telegram either way: make the database agree.
	if err := s.repo.RefundPayment(ctx, chargeID, ProPeriod); err != nil && !errors.Is(err, ErrAlreadyRefunded) {
		return p, fmt.Errorf("mark refunded: %w", err)
	}
	return p, nil
}

// refundUnrecorded returns Stars for a charge with no row: there is no Pro to
// take back.
func (s *Service) refundUnrecorded(ctx context.Context, chargeID string, payer int64) (Payment, error) {
	p := Payment{TgUserID: payer, ChargeID: chargeID}
	if err := s.pay.Refund(ctx, payer, chargeID); err != nil {
		return p, fmt.Errorf("refund stars: %w", err)
	}
	return p, nil
}
