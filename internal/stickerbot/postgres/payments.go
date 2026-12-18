package postgres

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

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
	// The amount is stored as charged, not checked against a price. Telegram's
	// amounts are far below the column's limit: a larger one is a broken update.
	if p.Amount < math.MinInt32 || p.Amount > math.MaxInt32 {
		return InsertPaymentParams{}, fmt.Errorf("payment amount %d out of range", p.Amount)
	}
	return InsertPaymentParams{
		UserID: uid, TgUserID: p.TgUserID, ChargeID: p.ChargeID, Payload: p.Payload,
		Amount: int32(p.Amount), Product: text(p.Product), Issue: text(string(p.Issue)),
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

func paymentFromRow(p StickersPayment) stickerbot.Payment {
	out := stickerbot.Payment{
		TgUserID: p.TgUserID, ChargeID: p.ChargeID, Payload: p.Payload,
		Currency: stickerbot.StarsCurrency, Amount: int(p.Amount),
		Product: p.Product.String, Issue: stickerbot.PaymentIssue(p.Issue.String),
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

// RefundPayment records a confirmed refund and retracts any granted Pro.
func (r *Repo) RefundPayment(ctx context.Context, chargeID string, payer int64, period time.Duration) (stickerbot.Payment, error) {
	var payment StickersPayment
	err := inTx(ctx, r.pool, func(q *Queries) error {
		var err error
		// The unique charge ID serializes this with InsertPayment, regardless
		// of which transaction got to the database first.
		payment, err = q.InsertRefundMarker(ctx, InsertRefundMarkerParams{ChargeID: chargeID, TgUserID: payer})
		if !errors.Is(err, pgx.ErrNoRows) {
			if err != nil {
				return fmt.Errorf("insert refund marker: %w", err)
			}
			return nil
		}
		payment, err = q.MarkPaymentRefunded(ctx, chargeID)
		if errors.Is(err, pgx.ErrNoRows) {
			return stickerbot.ErrAlreadyRefunded
		}
		if err != nil {
			return fmt.Errorf("mark payment refunded: %w", err)
		}
		if !payment.UserID.Valid {
			return nil
		}
		if err := q.ShortenPro(ctx, ShortenProParams{UserID: payment.UserID, Period: interval(period)}); err != nil {
			return fmt.Errorf("shorten pro: %w", err)
		}
		return nil
	})
	if err != nil {
		return stickerbot.Payment{}, err
	}
	return paymentFromRow(payment), nil
}
