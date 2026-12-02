package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/gdrive"
)

// FolderCache stores the folder ids found or created per user, cloud and cache
// key (the category slug, or another key the Drive adapter picks); it implements
// gdrive.FolderCache and the domain's Folders port. The gdrive.FolderCache
// methods are a Google Drive cache by definition, so every row they touch is
// docsbot.ProviderGoogle; the Folders methods name the cloud.
type FolderCache struct{ q *Queries }

var (
	_ gdrive.FolderCache = (*FolderCache)(nil)
	_ docsbot.Folders    = (*FolderCache)(nil)
)

// NewFolderCache wires FolderCache around an existing pool.
func NewFolderCache(pool *pgxpool.Pool) *FolderCache {
	return &FolderCache{q: New(pool)}
}

// FolderID returns the cached Drive folder id for (user, cacheKey).
func (r *FolderCache) FolderID(ctx context.Context, userID, cacheKey string) (string, bool, error) {
	return r.folderID(ctx, userID, docsbot.ProviderGoogle, cacheKey)
}

// folderID returns the cached folder id for (user, provider, cacheKey).
func (r *FolderCache) folderID(ctx context.Context, userID string, provider docsbot.Provider, cacheKey string) (string, bool, error) {
	uid, err := parseUUID(userID)
	if err != nil {
		return "", false, err
	}
	row, err := r.q.GetDriveFolder(ctx, GetDriveFolderParams{UserID: uid, Provider: string(provider), Category: cacheKey})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("get drive folder: %w", err)
	}
	return row.DriveFolderID, true, nil
}

// SaveFolderID stores (or replaces) the Drive folder id for (user, cacheKey).
func (r *FolderCache) SaveFolderID(ctx context.Context, userID, cacheKey, id string) error {
	uid, err := parseUUID(userID)
	if err != nil {
		return err
	}
	if _, err := r.q.UpsertDriveFolder(ctx, UpsertDriveFolderParams{
		UserID: uid, Provider: string(docsbot.ProviderGoogle), Category: cacheKey, DriveFolderID: id,
	}); err != nil {
		return fmt.Errorf("upsert drive folder: %w", err)
	}
	return nil
}

// DeleteFolders clears the user's cached folder ids in provider.
func (r *FolderCache) DeleteFolders(ctx context.Context, user docsbot.UserID, provider docsbot.Provider) error {
	uid, err := parseUUID(string(user))
	if err != nil {
		return err
	}
	if err := r.q.DeleteUserProviderFolders(ctx, DeleteUserProviderFoldersParams{UserID: uid, Provider: string(provider)}); err != nil {
		return fmt.Errorf("delete user provider folders: %w", err)
	}
	return nil
}

// DeleteFolderID drops the cached folder id for (user, cacheKey).
func (r *FolderCache) DeleteFolderID(ctx context.Context, userID, cacheKey string) error {
	uid, err := parseUUID(userID)
	if err != nil {
		return err
	}
	if err := r.q.DeleteDriveFolder(ctx, DeleteDriveFolderParams{UserID: uid, Provider: string(docsbot.ProviderGoogle), Category: cacheKey}); err != nil {
		return fmt.Errorf("delete drive folder: %w", err)
	}
	return nil
}

// CategoryFolderID returns the cached folder id of the user's category in provider.
func (r *FolderCache) CategoryFolderID(ctx context.Context, user docsbot.UserID, provider docsbot.Provider, cat docsbot.Category) (string, bool, error) {
	return r.folderID(ctx, string(user), provider, string(cat))
}
