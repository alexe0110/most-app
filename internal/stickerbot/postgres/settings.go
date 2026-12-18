package postgres

import (
	"context"
	"errors"
	"fmt"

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
