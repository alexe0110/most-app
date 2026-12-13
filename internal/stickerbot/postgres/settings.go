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
	out := stickerbot.Payment{
		TgUserID: p.TgUserID, ChargeID: p.ChargeID, Payload: p.Payload,
		Currency: stickerbot.StarsCurrency, Amount: int(p.Amount), RefundedAt: p.RefundedAt.Time,
	}
	if p.UserID.Valid {
		out.User = stickerbot.UserID(p.UserID.String())
	}
	return out, nil
}

// RefundPayment marks the payment refunded and takes its period off the
// payer's Pro, in one transaction.
func (r *Repo) RefundPayment(ctx context.Context, chargeID string, period time.Duration) error {
	return inTx(ctx, r.pool, func(q *Queries) error {
		p, err := q.GetPayment(ctx, chargeID)
		if err != nil {
			return notFound("get payment", err)
		}
		n, err := q.MarkPaymentRefunded(ctx, chargeID)
		if err != nil {
			return fmt.Errorf("mark payment refunded: %w", err)
		}
		if n == 0 {
			return stickerbot.ErrAlreadyRefunded
		}
		if !p.UserID.Valid { // the payer deleted their data: nothing to shorten
			return nil
		}
		if err := q.ShortenPro(ctx, ShortenProParams{UserID: p.UserID, Period: interval(period)}); err != nil {
			return fmt.Errorf("shorten pro: %w", err)
		}
		return nil
	})
}

// DeleteUserData deletes the user's packs and settings and unlinks their
// payments, in one transaction; the users row stays.
func (r *Repo) DeleteUserData(ctx context.Context, user stickerbot.UserID) error {
	uid, err := parseUUID(string(user))
	if err != nil {
		return err
	}
	return inTx(ctx, r.pool, func(q *Queries) error {
		if err := q.DeleteUserPacks(ctx, uid); err != nil {
			return fmt.Errorf("delete packs: %w", err)
		}
		if err := q.DeleteSettings(ctx, uid); err != nil {
			return fmt.Errorf("delete settings: %w", err)
		}
		if err := q.UnlinkPayments(ctx, uid); err != nil {
			return fmt.Errorf("unlink payments: %w", err)
		}
		return nil
	})
}
