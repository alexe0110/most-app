package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/alexe0110/most-app/internal/platform/tg"
)

// Users persists Telegram users in the table shared by the series; it
// implements the platform/tg Users port.
type Users struct{ q *Queries }

var _ tg.Users = (*Users)(nil)

// NewUsers wires Users around an existing pool.
func NewUsers(pool *pgxpool.Pool) *Users { return &Users{q: New(pool)} }

// defaultLang matches the users.lang column default.
const defaultLang = "ru"

// Ensure upserts a user by Telegram id and returns the internal id.
func (r *Users) Ensure(ctx context.Context, tgUserID int64, lang string) (string, error) {
	if lang == "" {
		lang = defaultLang
	}
	id, err := r.q.EnsureUser(ctx, EnsureUserParams{TgUserID: tgUserID, Lang: lang})
	if err != nil {
		return "", fmt.Errorf("ensure user: %w", err)
	}
	return id.String(), nil
}

// Lookup finds an active user without creating one.
func (r *Users) Lookup(ctx context.Context, tgUserID int64) (string, bool, error) {
	id, err := r.q.GetUserByTgID(ctx, tgUserID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("lookup user: %w", err)
	}
	return id.String(), true, nil
}
