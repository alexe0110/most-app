package stickerbottest

import (
	"context"
	"slices"
	"time"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

var _ stickerbot.Feedback = (*FakeRepo)(nil)

// FeedbackEntry is one recorded support request.
type FeedbackEntry struct {
	Record stickerbot.FeedbackRecord
	At     time.Time
}

// RecordFeedback stores the request stamped with the clock and drops the
// entries made before expired, like the Postgres retention.
func (r *FakeRepo) RecordFeedback(ctx context.Context, rec stickerbot.FeedbackRecord, expired time.Time) error {
	if err := r.before(ctx, "RecordFeedback"); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Feedbacks = slices.DeleteFunc(r.Feedbacks, func(f FeedbackEntry) bool { return f.At.Before(expired) })
	r.Feedbacks = append(r.Feedbacks, FeedbackEntry{Record: rec, At: r.Now()})
	return r.after("RecordFeedback")
}

// SeedFeedback stores a request of the user made at the given time, for limit tests.
func (r *FakeRepo) SeedFeedback(user stickerbot.UserID, at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Feedbacks = append(r.Feedbacks, FeedbackEntry{Record: stickerbot.FeedbackRecord{User: user}, At: at})
}

// CountFeedbackSince counts the user's recorded requests made at or after since.
func (r *FakeRepo) CountFeedbackSince(ctx context.Context, user stickerbot.UserID, since time.Time) (int, error) {
	if err := r.before(ctx, "CountFeedbackSince"); err != nil {
		return 0, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, f := range r.Feedbacks {
		if f.Record.User == user && !f.At.Before(since) {
			n++
		}
	}
	return n, r.after("CountFeedbackSince")
}

// FeedbackAuthor finds the Telegram id (TgUsers) of the user behind a recorded
// message.
func (r *FakeRepo) FeedbackAuthor(ctx context.Context, chatID int64, msgID int) (int64, error) {
	if err := r.before(ctx, "FeedbackAuthor"); err != nil {
		return 0, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, f := range r.Feedbacks {
		if f.Record.ChatID != chatID || !slices.Contains(f.Record.MessageIDs, msgID) {
			continue
		}
		if tg, ok := r.TgUsers[f.Record.User]; ok {
			return tg, r.after("FeedbackAuthor")
		}
	}
	return 0, stickerbot.ErrFeedbackNotFound
}

// Receipts lists the user's linked payments, newest recorded first.
func (r *FakeRepo) Receipts(ctx context.Context, user stickerbot.UserID, limit int) ([]stickerbot.Receipt, error) {
	if err := r.before(ctx, "Receipts"); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []stickerbot.Receipt
	for i := len(r.paidOrder) - 1; i >= 0 && len(out) < limit; i-- {
		if p := r.PaymentsByCharge[r.paidOrder[i]]; p.User == user && user != "" {
			out = append(out, r.receipt(p))
		}
	}
	return out, r.after("Receipts")
}

// Receipt finds a payment linked to the user.
func (r *FakeRepo) Receipt(ctx context.Context, user stickerbot.UserID, chargeID string) (stickerbot.Receipt, error) {
	if err := r.before(ctx, "Receipt"); err != nil {
		return stickerbot.Receipt{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.PaymentsByCharge[chargeID]
	if !ok || user == "" || p.User != user {
		return stickerbot.Receipt{}, stickerbot.ErrNotFound
	}
	return r.receipt(p), r.after("Receipt")
}

// receipt is the support view of a stored payment. r.mu is held.
func (r *FakeRepo) receipt(p stickerbot.Payment) stickerbot.Receipt {
	used, pending := r.used(p.ChargeID)
	return stickerbot.Receipt{
		ChargeID: p.ChargeID, Product: p.Product, Amount: p.Amount, PaidAt: r.paidAt[p.ChargeID],
		Grant: p.Grant, Units: p.Units, Used: used, Pending: pending, Issue: p.Issue, RefundedAt: p.RefundedAt,
	}
}
