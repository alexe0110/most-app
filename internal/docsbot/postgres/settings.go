package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// This file implements the docsbot.Repo methods behind /settings: the backup
// breakdown, the export listing, the inline switch and the one-transaction
// deletion of all of a user's data.

// BackupStatusCounts returns the user's saved-document counts grouped by backup_status.
func (r *Documents) BackupStatusCounts(ctx context.Context, user docsbot.UserID) ([]docsbot.BackupStatusCount, error) {
	uid, err := parseUUID(string(user))
	if err != nil {
		return nil, err
	}
	rows, err := r.q.DocumentBackupStatusCounts(ctx, uid)
	if err != nil {
		return nil, fmt.Errorf("backup status counts: %w", err)
	}
	out := make([]docsbot.BackupStatusCount, 0, len(rows))
	for _, row := range rows {
		out = append(out, docsbot.BackupStatusCount{
			Status: docsbot.BackupStatus(row.BackupStatus),
			Count:  int(row.N),
		})
	}
	return out, nil
}

// SavedForExport lists up to limit of the user's saved documents, oldest first.
func (r *Documents) SavedForExport(ctx context.Context, user docsbot.UserID, limit int) ([]docsbot.Document, error) {
	uid, err := parseUUID(string(user))
	if err != nil {
		return nil, err
	}
	rows, err := r.q.ListSavedDocumentsForExport(ctx, ListSavedDocumentsForExportParams{UserID: uid, Lim: int32(limit)})
	if err != nil {
		return nil, fmt.Errorf("list saved for export: %w", err)
	}
	return toDocuments(rows), nil
}

// DeleteUserData deletes the user's documents, drive_folders, integrations,
// settings, events and feedback links, clears their acquisition source and first-start mark and soft-deletes the
// user, all in one transaction.
func (r *Documents) DeleteUserData(ctx context.Context, user docsbot.UserID) error {
	uid, err := parseUUID(string(user))
	if err != nil {
		return err
	}
	return inTx(ctx, r.pool, func(q *Queries, _ pgx.Tx) error {
		if err := q.DeleteUserDocuments(ctx, uid); err != nil {
			return fmt.Errorf("delete user documents: %w", err)
		}
		if err := q.DeleteUserDriveFolders(ctx, uid); err != nil {
			return fmt.Errorf("delete user drive folders: %w", err)
		}
		if err := q.DeleteUserIntegrations(ctx, uid); err != nil {
			return fmt.Errorf("delete user integrations: %w", err)
		}
		if err := q.DeleteUserStatusMessages(ctx, uid); err != nil {
			return fmt.Errorf("delete user status messages: %w", err)
		}
		if err := q.DeleteUserDocsSettings(ctx, uid); err != nil {
			return fmt.Errorf("delete user docs settings: %w", err)
		}
		if err := q.DeleteUserEvents(ctx, uid); err != nil {
			return fmt.Errorf("delete user events: %w", err)
		}
		if err := q.DeleteUserFeedback(ctx, uid); err != nil {
			return fmt.Errorf("delete user feedback: %w", err)
		}
		if err := q.SoftDeleteUser(ctx, uid); err != nil {
			return fmt.Errorf("soft delete user: %w", err)
		}
		return nil
	})
}

// InlineEnabled reports whether the user allows sending documents from any chat;
// a user without a settings row has it on.
func (r *Documents) InlineEnabled(ctx context.Context, user docsbot.UserID) (bool, error) {
	uid, err := parseUUID(string(user))
	if err != nil {
		return false, err
	}
	on, err := r.q.GetInlineEnabled(ctx, uid)
	if err != nil {
		return false, fmt.Errorf("get inline enabled: %w", err)
	}
	return on, nil
}

// SetInlineEnabled stores the user's inline-mode switch.
func (r *Documents) SetInlineEnabled(ctx context.Context, user docsbot.UserID, on bool) error {
	uid, err := parseUUID(string(user))
	if err != nil {
		return err
	}
	if err := r.q.SetInlineEnabled(ctx, SetInlineEnabledParams{UserID: uid, InlineEnabled: on}); err != nil {
		return fmt.Errorf("set inline enabled: %w", err)
	}
	return nil
}

// StorageProvider returns the cloud the user chose, "" when none.
func (r *Documents) StorageProvider(ctx context.Context, user docsbot.UserID) (docsbot.Provider, error) {
	uid, err := parseUUID(string(user))
	if err != nil {
		return "", err
	}
	p, err := r.q.GetStorageProvider(ctx, uid)
	if err != nil {
		return "", fmt.Errorf("get storage provider: %w", err)
	}
	return docsbot.Provider(p), nil
}
