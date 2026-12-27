package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/gdrive"
)

// FolderCache stores the folder ids found or created per user, cloud, account
// and cache key (the category slug, or another key the Drive adapter picks); it
// implements gdrive.FolderCache and the domain's Folders port. A folder belongs
// to the account it was found in: reads match the account only, and an unknown
// account ("") matches nothing. The gdrive.FolderCache methods are a Google
// Drive cache by definition, so every row they touch is docsbot.ProviderGoogle;
// the Folders methods name the cloud.
type FolderCache struct {
	q    *Queries
	pool *pgxpool.Pool
}

var (
	_ gdrive.FolderCache = (*FolderCache)(nil)
	_ docsbot.Folders    = (*FolderCache)(nil)
)

// NewFolderCache wires FolderCache around an existing pool.
func NewFolderCache(pool *pgxpool.Pool) *FolderCache {
	return &FolderCache{q: New(pool), pool: pool}
}

// FolderID returns the cached Drive folder id for (user, account, cacheKey).
func (r *FolderCache) FolderID(ctx context.Context, userID, account, cacheKey string) (string, bool, error) {
	return r.folderID(ctx, userID, docsbot.ProviderGoogle, account, cacheKey)
}

// folderID returns the cached folder id for (user, provider, account, cacheKey).
func (r *FolderCache) folderID(ctx context.Context, userID string, provider docsbot.Provider, account, cacheKey string) (string, bool, error) {
	if account == "" {
		return "", false, nil
	}
	uid, err := parseUUID(userID)
	if err != nil {
		return "", false, err
	}
	row, err := r.q.GetDriveFolder(ctx, GetDriveFolderParams{UserID: uid, Provider: string(provider), Category: cacheKey, AccountKey: account})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("get drive folder: %w", err)
	}
	return row.DriveFolderID, true, nil
}

// SaveFolderID stores (or replaces) the Drive folder id for (user, cacheKey),
// found in account. An unknown account stores nothing.
func (r *FolderCache) SaveFolderID(ctx context.Context, userID, account, cacheKey, id string) error {
	if account == "" {
		return nil
	}
	uid, err := parseUUID(userID)
	if err != nil {
		return err
	}
	return inTx(ctx, r.pool, func(q *Queries, _ pgx.Tx) error {
		if err := lockOwner(ctx, q, uid); err != nil {
			return err
		}
		if err := lockCloudBinding(ctx, q, uid, true); err != nil {
			return err
		}
		if _, err := q.UpsertDriveFolder(ctx, UpsertDriveFolderParams{
			UserID: uid, Provider: string(docsbot.ProviderGoogle), Category: cacheKey, DriveFolderID: id, AccountKey: account,
		}); err != nil {
			return fmt.Errorf("upsert drive folder: %w", err)
		}
		return nil
	})
}

// DeleteFolderID drops the cached folder id for (user, account, cacheKey).
func (r *FolderCache) DeleteFolderID(ctx context.Context, userID, account, cacheKey string) error {
	uid, err := parseUUID(userID)
	if err != nil {
		return err
	}
	if err := r.q.DeleteDriveFolder(ctx, DeleteDriveFolderParams{
		UserID: uid, Provider: string(docsbot.ProviderGoogle), Category: cacheKey, AccountKey: account,
	}); err != nil {
		return fmt.Errorf("delete drive folder: %w", err)
	}
	return nil
}

// CategoryFolderID returns the cached folder id of the user's category in
// provider, found in account.
func (r *FolderCache) CategoryFolderID(ctx context.Context, user docsbot.UserID, provider docsbot.Provider, account docsbot.AccountKey, cat docsbot.Category) (string, bool, error) {
	return r.folderID(ctx, string(user), provider, string(account), string(cat))
}

// FolderPending checks reservations by verified account, including ones made
// by another user connected to the same account; the latest one counts.
func (r *FolderCache) FolderPending(ctx context.Context, account, key string) (time.Duration, bool, error) {
	seconds, err := r.q.DriveFolderReservationAge(ctx, DriveFolderReservationAgeParams{AccountKey: account, Category: key})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("get folder reservation: %w", err)
	}
	return time.Duration(seconds * float64(time.Second)), true, nil
}

// ReserveFolder marks a folder as being created, so a lost reply is not retried blindly.
func (r *FolderCache) ReserveFolder(ctx context.Context, user, account, key string) error {
	return r.SaveFolderID(ctx, user, account, key, "pending")
}

// ClearFolderPending drops the reservation once the folder exists, its creation
// was refused, or nothing came of it in time.
func (r *FolderCache) ClearFolderPending(ctx context.Context, user, account, key string) error {
	uid, err := parseUUID(user)
	if err != nil {
		return err
	}
	return inTx(ctx, r.pool, func(q *Queries, _ pgx.Tx) error {
		if err := lockCloudBinding(ctx, q, uid, true); err != nil {
			return err
		}
		return q.ClearDriveFolderReservation(ctx, ClearDriveFolderReservationParams{AccountKey: account, Category: key})
	})
}
