package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/alexe0110/most-app/internal/platform/stars"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// AddPayment records a charge once and grants its period, in one transaction.
// The insert claims the charge first: a concurrent delivery of the same charge
// waits for it and then finds the charge recorded.
func (r *Repo) AddPayment(ctx context.Context, p stickerbot.Payment, period time.Duration, at time.Time) (stickerbot.Settlement, error) {
	params, err := insertPaymentParams(p)
	if err != nil {
		return stickerbot.Settlement{}, err
	}
	var out stickerbot.Settlement
	err = inTx(ctx, r.pool, func(q *Queries) error {
		_, err := q.InsertPayment(ctx, params)
		if errors.Is(err, pgx.ErrNoRows) {
			out, err = recordedPayment(ctx, q, p.ChargeID)
			return err
		}
		if err != nil {
			return fmt.Errorf("insert payment: %w", err)
		}
		out = stickerbot.Settlement{Payment: p, Added: true}
		if period <= 0 || !params.UserID.Valid {
			return nil
		}
		until, err := q.GrantPro(ctx, GrantProParams{UserID: params.UserID, At: ts(at), Period: interval(period)})
		if err != nil {
			return fmt.Errorf("grant pro: %w", err)
		}
		grant := stickerbot.Grant{Start: until.Time.Add(-period), End: until.Time}
		err = q.SetPaymentGrant(ctx, SetPaymentGrantParams{
			ChargeID: p.ChargeID, PeriodStart: ts(grant.Start), PeriodEnd: ts(grant.End),
		})
		if err != nil {
			return fmt.Errorf("set payment grant: %w", err)
		}
		out.Payment.Grant, out.ProUntil = grant, until.Time
		return nil
	})
	if err != nil {
		return stickerbot.Settlement{}, err
	}
	return out, nil
}

func insertPaymentParams(p stickerbot.Payment) (InsertPaymentParams, error) {
	var uid pgtype.UUID
	if p.User != "" {
		var err error
		if uid, err = parseUUID(string(p.User)); err != nil {
			return InsertPaymentParams{}, err
		}
	}
	return InsertPaymentParams{
		UserID: uid, TgUserID: p.TgUserID, ChargeID: p.ChargeID, Payload: p.Payload,
		Amount: int64(p.Amount), Product: text(p.Product), Issue: text(string(p.Issue)),
		Units: pgtype.Int4{Int32: int32(p.Units), Valid: p.Units > 0}, //nolint:gosec // units of an offer, a few
	}, nil
}

// recordedPayment settles a charge recorded before: nothing changes, and the
// end of Pro shows only for a linked charge that granted it.
func recordedPayment(ctx context.Context, q *Queries, chargeID string) (stickerbot.Settlement, error) {
	row, err := q.GetPayment(ctx, chargeID)
	if err != nil {
		return stickerbot.Settlement{}, fmt.Errorf("lookup duplicate payment: %w", err)
	}
	if row.RefundedAt.Valid {
		return stickerbot.Settlement{}, stickerbot.ErrAlreadyRefunded
	}
	out := stickerbot.Settlement{Payment: paymentFromRow(row)}
	if !row.UserID.Valid || !row.PeriodEnd.Valid {
		return out, nil
	}
	settings, err := q.GetSettings(ctx, row.UserID)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return stickerbot.Settlement{}, fmt.Errorf("get settings: %w", err)
	}
	out.ProUntil = settings.ProUntil.Time
	return out, nil
}

// Payment returns the payment with this Telegram charge id.
func (r *Repo) Payment(ctx context.Context, chargeID string) (stickerbot.Payment, error) {
	p, err := r.q.GetPayment(ctx, chargeID)
	if err != nil {
		return stickerbot.Payment{}, notFound("get payment", err)
	}
	return paymentFromRow(p), nil
}

// Payments returns the rows that exist for the requested Telegram charge IDs.
func (r *Repo) Payments(ctx context.Context, chargeIDs []string) ([]stickerbot.Payment, error) {
	rows, err := r.q.GetPayments(ctx, chargeIDs)
	if err != nil {
		return nil, fmt.Errorf("get payments: %w", err)
	}
	payments := make([]stickerbot.Payment, 0, len(rows))
	for _, row := range rows {
		payments = append(payments, paymentFromRow(row))
	}
	return payments, nil
}

// OpenPaymentCases counts the unrefunded charges recorded with an issue.
func (r *Repo) OpenPaymentCases(ctx context.Context) (int, error) {
	n, err := r.q.CountOpenPaymentCases(ctx)
	if err != nil {
		return 0, fmt.Errorf("count open payment cases: %w", err)
	}
	return int(n), nil
}

// HasOpenPaymentCase reports whether the payer has one of them.
func (r *Repo) HasOpenPaymentCase(ctx context.Context, tgUserID int64) (bool, error) {
	open, err := r.q.HasOpenPaymentCase(ctx, tgUserID)
	if err != nil {
		return false, fmt.Errorf("find open payment case: %w", err)
	}
	return open, nil
}

// Receipts lists the user's own payments, newest first.
func (r *Repo) Receipts(ctx context.Context, user stickerbot.UserID, limit int) ([]stickerbot.Receipt, error) {
	uid, err := parseUUID(string(user))
	if err != nil {
		return nil, err
	}
	rows, err := r.q.ListUserPayments(ctx, ListUserPaymentsParams{UserID: uid, MaxRows: int32(limit)}) //nolint:gosec // limit is a small constant
	if err != nil {
		return nil, fmt.Errorf("list user payments: %w", err)
	}
	out := make([]stickerbot.Receipt, len(rows))
	for i, row := range rows {
		out[i] = receiptFromRow(row.StickersPayment, row.Used, row.Pending)
	}
	return out, nil
}

// Receipt returns one of the user's own payments.
func (r *Repo) Receipt(ctx context.Context, user stickerbot.UserID, chargeID string) (stickerbot.Receipt, error) {
	uid, err := parseUUID(string(user))
	if err != nil {
		return stickerbot.Receipt{}, err
	}
	row, err := r.q.GetUserPayment(ctx, GetUserPaymentParams{UserID: uid, ChargeID: chargeID})
	if err != nil {
		return stickerbot.Receipt{}, notFound("get user payment", err)
	}
	return receiptFromRow(row.StickersPayment, row.Used, row.Pending), nil
}

func receiptFromRow(row StickersPayment, used, pending int64) stickerbot.Receipt {
	p := paymentFromRow(row)
	return stickerbot.Receipt{
		ChargeID: p.ChargeID, Product: p.Product, Amount: p.Amount, PaidAt: row.CreatedAt.Time,
		Grant: p.Grant, Units: p.Units, Used: int(used), Pending: int(pending), Issue: p.Issue, RefundedAt: p.RefundedAt,
	}
}

func paymentFromRow(p StickersPayment) stickerbot.Payment {
	out := stickerbot.Payment{
		TgUserID: p.TgUserID, ChargeID: p.ChargeID, Payload: p.Payload,
		Currency: stars.Currency, Amount: int(p.Amount),
		Product: p.Product.String, Units: int(p.Units.Int32), Issue: stickerbot.PaymentIssue(p.Issue.String),
		RefundedAt: p.RefundedAt.Time,
	}
	if p.UserID.Valid {
		out.User = stickerbot.UserID(p.UserID.String())
	}
	if p.PeriodStart.Valid && p.PeriodEnd.Valid {
		out.Grant = stickerbot.Grant{Start: p.PeriodStart.Time, End: p.PeriodEnd.Time}
	}
	return out
}

// RefundPayment records a confirmed refund once and retracts the unused rest
// of the charge's grant, in one transaction.
func (r *Repo) RefundPayment(ctx context.Context, chargeID string, payer int64, at time.Time) (stickerbot.Refund, error) {
	var out stickerbot.Refund
	err := inTx(ctx, r.pool, func(q *Queries) error {
		// The unique charge ID serializes this with InsertPayment, regardless
		// of which transaction got to the database first.
		marker, err := q.InsertRefundMarker(ctx, InsertRefundMarkerParams{ChargeID: chargeID, TgUserID: payer, At: ts(at)})
		if err == nil {
			out = stickerbot.Refund{Payment: paymentFromRow(marker)}
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("insert refund marker: %w", err)
		}
		out, err = refundRecorded(ctx, q, chargeID, at)
		return err
	})
	if err != nil && !errors.Is(err, stickerbot.ErrAlreadyRefunded) {
		return stickerbot.Refund{}, err
	}
	return out, err
}

// refundRecorded refunds a charge recorded before. It locks the payer's row,
// then their settings and the payment row. The first queues it with the user's
// other refunds and with ReserveUse, so a unit is not taken from a purchase
// being refunded. A concurrent grant holds only its own uncommitted payment row
// while it waits for settings, a row the shift does not see.
func refundRecorded(ctx context.Context, q *Queries, chargeID string, at time.Time) (stickerbot.Refund, error) {
	seen, err := q.GetPayment(ctx, chargeID)
	if err != nil {
		return stickerbot.Refund{}, fmt.Errorf("get payment: %w", err)
	}
	if seen.UserID.Valid {
		if _, err := q.LockUser(ctx, seen.UserID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return stickerbot.Refund{}, fmt.Errorf("lock user: %w", err)
		}
		if _, err := q.LockSettings(ctx, seen.UserID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return stickerbot.Refund{}, fmt.Errorf("lock settings: %w", err)
		}
	}
	// Read again under the lock: a concurrent data deletion may have
	// unlinked the charge since.
	row, err := q.GetPaymentForUpdate(ctx, chargeID)
	if err != nil {
		return stickerbot.Refund{}, fmt.Errorf("lock payment: %w", err)
	}
	// Counted under the user's lock, so what is being reserved now is either
	// counted or finds the purchase refunded.
	uses, err := q.CountPaymentUses(ctx, row.ID)
	if err != nil {
		return stickerbot.Refund{}, fmt.Errorf("count mosaics of the payment: %w", err)
	}
	if row.RefundedAt.Valid {
		return stickerbot.Refund{
			Payment: paymentFromRow(row), Used: int(uses.Used), Pending: int(uses.Pending),
		}, stickerbot.ErrAlreadyRefunded
	}
	grant := paymentFromRow(row).Grant
	end, shift := stickerbot.Retract(grant, at)
	refunded, err := q.MarkPaymentRefunded(ctx, MarkPaymentRefundedParams{
		ChargeID: chargeID, At: ts(at), PeriodEnd: pgtype.Timestamptz{Time: end, Valid: !grant.IsZero()},
	})
	if err != nil {
		return stickerbot.Refund{}, fmt.Errorf("mark payment refunded: %w", err)
	}
	out := stickerbot.Refund{Payment: paymentFromRow(refunded), Used: int(uses.Used), Pending: int(uses.Pending)}
	if !row.UserID.Valid {
		return out, nil
	}
	out.ProUntil, err = retractPro(ctx, q, row, grant.End, shift)
	if err != nil {
		return stickerbot.Refund{}, err
	}
	return out, nil
}

// retractPro moves the payer's grants stacked from stackedFrom and their Pro
// end back by shift, and returns the end of Pro.
func retractPro(ctx context.Context, q *Queries, p StickersPayment, stackedFrom time.Time, shift time.Duration) (time.Time, error) {
	if shift <= 0 {
		settings, err := q.GetSettings(ctx, p.UserID)
		if errors.Is(err, pgx.ErrNoRows) {
			return time.Time{}, nil
		}
		if err != nil {
			return time.Time{}, fmt.Errorf("get settings: %w", err)
		}
		return settings.ProUntil.Time, nil
	}
	err := q.ShiftGrants(ctx, ShiftGrantsParams{
		UserID: p.UserID, ChargeID: p.ChargeID, StackedFrom: ts(stackedFrom), Shift: interval(shift),
	})
	if err != nil {
		return time.Time{}, fmt.Errorf("shift grants: %w", err)
	}
	until, err := q.ShortenPro(ctx, ShortenProParams{UserID: p.UserID, Shift: interval(shift)})
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("shorten pro: %w", err)
	}
	return until.Time, nil
}
