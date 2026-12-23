package stickerbot

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// CompletePayment settles a charge Telegram has taken and records it once. A
// charge for an offer ever sold, on sale now or not, paid by the user its
// invoice was issued to, gives them what that offer buys: a longer Pro or
// mosaics. Any other charge is recorded as charged with its issue and gives
// nothing: the Stars are taken, so support refunds it. Telegram may deliver the
// same charge twice; the second time changes nothing.
func (s *Service) CompletePayment(ctx context.Context, p Payment) (Settlement, error) {
	offer, issue := settle(p)
	if issue == "" && p.User == "" {
		issue = IssueNoProfile
	}
	p.Product, p.Issue = offer.Product, issue
	if issue != "" {
		offer.Period, offer.Units = 0, 0
	}
	p.Units = offer.Units
	now := s.now()
	st, err := s.addPayment(ctx, p, offer.Period, now)
	if err != nil {
		return Settlement{}, fmt.Errorf("record payment: %w", err)
	}
	if !st.ProUntil.After(now) {
		// A charge delivered again after its Pro ended: adapters never show a
		// past date.
		st.ProUntil = time.Time{}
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

// addPayment records a charge. The write may go through and lose its answer, so it
// is tried once more. A charge recorded by then counts as added here, though it may
// have been recorded before: a second thank-you does no harm, while "already
// recorded", or no word at all, leaves the payer unsure what they bought.
func (s *Service) addPayment(ctx context.Context, p Payment, period time.Duration, at time.Time) (Settlement, error) {
	st, err := s.repo.AddPayment(ctx, p, period, at)
	if err == nil || errors.Is(err, ErrAlreadyRefunded) {
		return st, err
	}
	ctx, cancel := settleCtx(ctx) // a fresh budget: the first try may have used up its own
	defer cancel()
	st, againErr := s.repo.AddPayment(ctx, p, period, at)
	if againErr != nil {
		return Settlement{}, fmt.Errorf("%w; again: %w", err, againErr)
	}
	s.log.WarnContext(ctx, "payment recorded on the second try", "charge_id", p.ChargeID, "err", err)
	st.Added = true
	return st, nil
}

// Refund returns a payment's Stars and takes back what the payer has not used of
// it: the rest of its grant (Retract) or the mosaics left. Only the bot's admin
// may call it; the adapter checks that. A charge the bot never recorded (the
// database failed) is refunded to payer, the payer's Telegram id from the log;
// payer 0 means "look it up".
func (s *Service) Refund(ctx context.Context, chargeID string, payer int64) (Refund, error) {
	p, err := s.repo.Payment(ctx, chargeID)
	unrecorded := errors.Is(err, ErrNotFound) && payer != 0
	if unrecorded {
		p = Payment{TgUserID: payer, ChargeID: chargeID}
	} else if err != nil {
		return Refund{}, fmt.Errorf("payment: %w", err)
	}
	if !p.RefundedAt.IsZero() {
		return Refund{Payment: p}, ErrAlreadyRefunded
	}
	apiErr := s.pay.Refund(ctx, p.TgUserID, chargeID)
	if apiErr != nil && !errors.Is(apiErr, ErrAlreadyRefunded) {
		return Refund{Payment: p}, fmt.Errorf("refund stars: %w", apiErr)
	}

	refunded, err := s.RecordRefund(ctx, p.ChargeID, p.TgUserID)
	if err != nil {
		return Refund{Payment: p}, err
	}
	if unrecorded && errors.Is(apiErr, ErrAlreadyRefunded) {
		return refunded, ErrAlreadyRefunded
	}
	return refunded, nil
}

// RecordRefund applies a refund Telegram confirmed, without reissuing it. It
// is the one idempotent path for every refund: the admin's, Telegram's
// notice and reconciliation; ErrAlreadyRefunded the second time, with the
// refund as recorded.
func (s *Service) RecordRefund(ctx context.Context, chargeID string, payer int64) (Refund, error) {
	now := s.now()
	r, err := s.repo.RefundPayment(ctx, chargeID, payer, now)
	if err != nil {
		return r, fmt.Errorf("record refunded payment: %w", err)
	}
	if !r.ProUntil.After(now) {
		// Pro has ended: adapters never show a past date.
		r.ProUntil = time.Time{}
	}
	return r, nil
}
