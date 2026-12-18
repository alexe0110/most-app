package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

// Settings returns the user's settings; a user without a row has the zero value.
func (r *Repo) Settings(ctx context.Context, user stickerbot.UserID) (stickerbot.Settings, error) {
	uid, err := parseUUID(string(user))
	if err != nil {
		return stickerbot.Settings{}, err
	}
	row, err := r.q.GetSettings(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return stickerbot.Settings{}, nil
	}
	if err != nil {
		return stickerbot.Settings{}, fmt.Errorf("get settings: %w", err)
	}
	return stickerbot.Settings{ProUntil: row.ProUntil.Time, NextTitle: row.NextTitle.String}, nil
}

// SetNextTitle stores the title for the user's next sticker pack.
func (r *Repo) SetNextTitle(ctx context.Context, user stickerbot.UserID, title string) error {
	uid, err := parseUUID(string(user))
	if err != nil {
		return err
	}
	if err := r.q.SetNextTitle(ctx, SetNextTitleParams{UserID: uid, NextTitle: text(title)}); err != nil {
		return fmt.Errorf("set next title: %w", err)
	}
	return nil
}

// AddPayment records the payment and extends Pro in one transaction; a charge
// seen before changes nothing.
func (r *Repo) AddPayment(ctx context.Context, p stickerbot.Payment, period time.Duration) (time.Time, bool, error) {
	uid, err := parseUUID(string(p.User))
	if err != nil {
		return time.Time{}, false, err
	}
	var until time.Time
	added := true
	err = inTx(ctx, r.pool, func(q *Queries) error {
		_, err := q.InsertPayment(ctx, InsertPaymentParams{
			UserID: uid, TgUserID: p.TgUserID, ChargeID: p.ChargeID, Payload: p.Payload,
			Amount: int32(p.Amount), //nolint:gosec // checked against ProPrice before
		})
		if errors.Is(err, pgx.ErrNoRows) {
			added = false
			payment, err := q.GetPayment(ctx, p.ChargeID)
			if err != nil {
				return fmt.Errorf("lookup duplicate payment: %w", err)
			}
			if payment.RefundedAt.Valid {
				return stickerbot.ErrAlreadyRefunded
			}
			row, err := q.GetSettings(ctx, uid)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("get settings: %w", err)
			}
			until = row.ProUntil.Time
			return nil
		}
		if err != nil {
			return fmt.Errorf("insert payment: %w", err)
		}
		t, err := q.ExtendPro(ctx, ExtendProParams{UserID: uid, Period: interval(period)})
		if err != nil {
			return fmt.Errorf("extend pro: %w", err)
		}
		until = t.Time
		return nil
	})
	if err != nil {
		return time.Time{}, false, err
	}
	return until, added, nil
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
		Currency: stickerbot.StarsCurrency, Amount: int(p.Amount), RefundedAt: p.RefundedAt.Time,
	}
	if p.UserID.Valid {
		out.User = stickerbot.UserID(p.UserID.String())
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

// DeleteUserData deletes the user; the schema's foreign keys take their packs
// and settings with them and keep their payments, unlinked. One statement, so
// it is atomic without a transaction.
func (r *Repo) DeleteUserData(ctx context.Context, user stickerbot.UserID) error {
	uid, err := parseUUID(string(user))
	if err != nil {
		return err
	}
	if err := r.q.DeleteUser(ctx, uid); err != nil {
		return fmt.Errorf("delete user: %w", err)
	}
	return nil
}
