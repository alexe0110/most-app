package postgres

import (
	"context"
	"fmt"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// This file implements the docsbot.Repo methods behind the explicit copy
// check: the keyset listing of recorded copies and its counts.

// CopiesToCheck lists up to q.Limit of the user's saved documents with a copy
// recorded in q.Provider, not known to be in another account than q.Account,
// after the cursor, ordered by (created_at, id).
func (r *Documents) CopiesToCheck(ctx context.Context, user docsbot.UserID, q docsbot.CopyQuery) ([]docsbot.Document, error) {
	uid, err := parseUUID(string(user))
	if err != nil {
		return nil, err
	}
	afterID, afterAt, err := exportCursor(q.After)
	if err != nil {
		return nil, err
	}
	rows, err := r.q.ListCopiesToCheck(ctx, ListCopiesToCheckParams{
		UserID: uid, Provider: optionalText(string(q.Provider)), Account: string(q.Account),
		AfterID: afterID, AfterCreatedAt: afterAt, Lim: int32(q.Limit),
	})
	if err != nil {
		return nil, fmt.Errorf("list copies to check: %w", err)
	}
	return toDocuments(rows), nil
}

// CountCopiesToCheck counts the documents CopiesToCheck goes through: all of
// them, and those after q.After.
func (r *Documents) CountCopiesToCheck(ctx context.Context, user docsbot.UserID, q docsbot.CopyQuery) (total, after int, err error) {
	uid, err := parseUUID(string(user))
	if err != nil {
		return 0, 0, err
	}
	afterID, afterAt, err := exportCursor(q.After)
	if err != nil {
		return 0, 0, err
	}
	row, err := r.q.CountCopiesToCheck(ctx, CountCopiesToCheckParams{
		UserID: uid, Provider: optionalText(string(q.Provider)), Account: string(q.Account),
		AfterID: afterID, AfterCreatedAt: afterAt,
	})
	if err != nil {
		return 0, 0, fmt.Errorf("count copies to check: %w", err)
	}
	return int(row.Total), int(row.After), nil
}
