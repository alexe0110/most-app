package stickerbot

import (
	"context"
	"errors"
	"fmt"
)

// CompletePayment settles a charge Telegram has taken and records it once. A
// charge for an offer ever sold, paid by the user its invoice was issued to,
// extends their Pro by that offer's period. Any other charge is recorded as
// charged with its issue and no Pro: the Stars are taken, so support grants
// or refunds it. Telegram may deliver the same charge twice; the second time
// changes nothing.
func (s *Service) CompletePayment(ctx context.Context, p Payment) (Settlement, error) {
	offer, issue := settle(p)
	if issue == "" && p.User == "" {
		issue = IssueNoProfile
	}
	p.Product, p.Issue = offer.Product, issue
	period := offer.Period
	if issue != "" {
		period = 0
	}
	st, err := s.repo.AddPayment(ctx, p, period, s.now())
	if err != nil {
		return Settlement{}, fmt.Errorf("record payment: %w", err)
	}
	switch {
	case !st.Added:
		s.log.InfoContext(ctx, "payment delivered again")
	case issue != "":
		s.log.WarnContext(ctx, "payment needs support",
			"charge_id", p.ChargeID, "tg_user_id", p.TgUserID, "issue", string(issue))
	}
	return st, nil
}

// Refund returns a payment's Stars and takes its period off the payer's Pro.
// Only the bot's admin may call it; the adapter checks that. A charge the bot
// never recorded (the database failed) is refunded to payer, the payer's
// Telegram id from the log; payer 0 means "look it up".
func (s *Service) Refund(ctx context.Context, chargeID string, payer int64) (Payment, error) {
	p, err := s.repo.Payment(ctx, chargeID)
	unrecorded := errors.Is(err, ErrNotFound) && payer != 0
	if unrecorded {
		p = Payment{TgUserID: payer, ChargeID: chargeID}
	} else if err != nil {
		return Payment{}, fmt.Errorf("payment: %w", err)
	}
	if !p.RefundedAt.IsZero() {
		return p, ErrAlreadyRefunded
	}
	apiErr := s.pay.Refund(ctx, p.TgUserID, chargeID)
	if apiErr != nil && !errors.Is(apiErr, ErrAlreadyRefunded) {
		return p, fmt.Errorf("refund stars: %w", apiErr)
	}

	refunded, err := s.RecordRefund(ctx, p.ChargeID, p.TgUserID)
	if errors.Is(err, ErrAlreadyRefunded) {
		return p, err
	}
	if err != nil {
		return p, err
	}
	if unrecorded && errors.Is(apiErr, ErrAlreadyRefunded) {
		return refunded, ErrAlreadyRefunded
	}
	return refunded, nil
}

// RecordRefund applies a refund confirmed by Telegram without reissuing it.
func (s *Service) RecordRefund(ctx context.Context, chargeID string, payer int64) (Payment, error) {
	payment, err := s.repo.RefundPayment(ctx, chargeID, payer, ProPeriod)
	if err != nil {
		return Payment{}, fmt.Errorf("record refunded payment: %w", err)
	}
	return payment, nil
}
