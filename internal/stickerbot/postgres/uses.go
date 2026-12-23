package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

// Allowance returns what the user can make mosaics with at the given time.
func (r *Repo) Allowance(ctx context.Context, user stickerbot.UserID, at time.Time) (stickerbot.Allowance, error) {
	uid, err := parseUUID(string(user))
	if err != nil {
		return stickerbot.Allowance{}, err
	}
	return allowance(ctx, r.q, uid, at)
}

// allowance reads the parts one by one. ReserveUse decides by them and holds
// the user's lock, which every change that takes something away from the user
// waits for; what others may add meanwhile is only not counted yet.
func allowance(ctx context.Context, q *Queries, uid pgtype.UUID, at time.Time) (stickerbot.Allowance, error) {
	settings, err := q.GetSettings(ctx, uid)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return stickerbot.Allowance{}, fmt.Errorf("get settings: %w", err)
	}
	counts, err := q.CountMosaicUses(ctx, CountMosaicUsesParams{UserID: uid, Since: ts(at.Add(-stickerbot.FreeWindow))})
	if err != nil {
		return stickerbot.Allowance{}, fmt.Errorf("count mosaics: %w", err)
	}
	rows, err := q.ListLots(ctx, uid)
	if err != nil {
		return stickerbot.Allowance{}, fmt.Errorf("list purchased mosaics: %w", err)
	}
	lots := make([]stickerbot.Lot, len(rows))
	for i, row := range rows {
		lots[i] = stickerbot.Lot{ChargeID: row.ChargeID, Left: int(row.UnitsLeft)}
	}
	return stickerbot.Allowance{
		ProUntil: settings.ProUntil.Time, FreeUsed: int(counts.FreeUsed), Lots: lots, Pending: int(counts.Pending),
	}, nil
}

// ReserveUse decides what a mosaic takes and records the attempt with it. The
// lock of the user's row queues it with the user's other attempts and refunds.
func (r *Repo) ReserveUse(ctx context.Context, u stickerbot.NewUse) error {
	uid, err := parseUUID(string(u.User))
	if err != nil {
		return err
	}
	id, err := parseUUID(string(u.ID))
	if err != nil {
		return err
	}
	return inTx(ctx, r.pool, func(q *Queries) error {
		if _, err := q.LockUser(ctx, uid); err != nil {
			return notFound("lock user", err)
		}
		a, err := allowance(ctx, q, uid, u.At)
		if err != nil {
			return err
		}
		source, charge, err := a.Choose(u.At, u.Shown)
		if err != nil {
			return err
		}
		err = q.InsertMosaicUse(ctx, InsertMosaicUseParams{
			ID: id, UserID: uid, Source: string(source), ChargeID: text(charge), SetName: u.Set, Title: u.Title,
			Cols: int32(u.Grid.Cols), Rows: int32(u.Grid.Rows), CreatedAt: ts(u.At), //nolint:gosec // bounded by Telegram limits
		})
		if err != nil {
			return fmt.Errorf("insert mosaic use: %w", err)
		}
		return nil
	})
}

// lockUse locks the unsettled attempt a pack is about to commit; ErrUseGone if
// there is none. The user's row comes first: inserting the pack needs it, and a
// data deletion holds it while its cascade waits for the attempt.
func lockUse(ctx context.Context, q *Queries, uid, use pgtype.UUID) error {
	_, err := q.LockUser(ctx, uid)
	if err == nil {
		_, err = q.LockReservedUse(ctx, LockReservedUseParams{ID: use, UserID: uid})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return stickerbot.ErrUseGone
	}
	if err != nil {
		return fmt.Errorf("lock mosaic use: %w", err)
	}
	return nil
}

// ReleaseUse gives back what an unsettled attempt took. It locks only the
// attempt's row, so it cannot deadlock with those who lock the user first.
func (r *Repo) ReleaseUse(ctx context.Context, id stickerbot.UseID) (bool, error) {
	uid, err := parseUUID(string(id))
	if err != nil {
		return false, err
	}
	n, err := r.q.ReleaseMosaicUse(ctx, uid)
	if err != nil {
		return false, fmt.Errorf("release mosaic use: %w", err)
	}
	return n > 0, nil
}

// StaleUses lists everyone's unsettled attempts made before t, oldest first, a
// page of those that come after the given one.
func (r *Repo) StaleUses(ctx context.Context, t time.Time, after stickerbot.StaleUse, limit int) ([]stickerbot.StaleUse, error) {
	afterID := pgtype.UUID{Valid: true} // with the zero time, before any attempt
	if after.ID != "" {
		var err error
		if afterID, err = parseUUID(string(after.ID)); err != nil {
			return nil, err
		}
	}
	rows, err := r.q.ListStaleUses(ctx, ListStaleUsesParams{
		Before: ts(t), AfterAt: ts(after.At), AfterID: afterID, MaxRows: int32(limit), //nolint:gosec // limit is a small constant
	})
	if err != nil {
		return nil, fmt.Errorf("list stale mosaic uses: %w", err)
	}
	out := make([]stickerbot.StaleUse, len(rows))
	for i, row := range rows {
		out[i] = stickerbot.StaleUse{
			ID:   stickerbot.UseID(row.ID.String()),
			User: stickerbot.User{ID: stickerbot.UserID(row.UserID.String()), TgID: row.TgUserID},
			Set:  row.SetName, Grid: stickerbot.Grid{Cols: int(row.Cols), Rows: int(row.Rows)}, At: row.CreatedAt.Time,
		}
	}
	return out, nil
}

// eventProps is the JSON stored in events.props. Empty fields are left out, and
// the struct is the only way to get a prop in: free text cannot slip through.
type eventProps struct {
	Entry   string `json:"entry,omitempty"`
	Product string `json:"product,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// RecordEvent stores one product event; an empty user stores it anonymously.
func (r *Repo) RecordEvent(ctx context.Context, e stickerbot.Event) error {
	var uid pgtype.UUID // invalid: stored as NULL
	if e.User != "" {
		var err error
		if uid, err = parseUUID(string(e.User)); err != nil {
			return err
		}
	}
	props, err := json.Marshal(eventProps{
		Entry: string(e.Props.Entry), Product: e.Props.Product, Reason: string(e.Props.Reason),
	})
	if err != nil {
		return fmt.Errorf("marshal event props: %w", err)
	}
	if err := r.q.InsertEvent(ctx, InsertEventParams{UserID: uid, Name: string(e.Name), Props: props}); err != nil {
		return fmt.Errorf("insert event %s: %w", e.Name, err)
	}
	return nil
}

// DeleteEventsBefore deletes everyone's events made before t.
func (r *Repo) DeleteEventsBefore(ctx context.Context, t time.Time) error {
	if err := r.q.DeleteEventsBefore(ctx, ts(t)); err != nil {
		return fmt.Errorf("delete events: %w", err)
	}
	return nil
}
