package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// This file implements the docsbot.Repo methods behind /settings: the backup
// breakdown, the export listing, the inline switch and the one-transaction
// deletion of all of a user's data.

// BackupStatusCounts returns the user's saved-document counts grouped by the
// state of the upload and of the copy.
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
			Status:     docsbot.BackupStatus(row.BackupStatus),
			Reason:     docsbot.BackupReason(row.BackupReason),
			Provider:   docsbot.Provider(row.BackupProvider.String),
			Account:    docsbot.AccountKey(row.BackupAccount),
			Sync:       docsbot.SyncStatus(row.SyncStatus),
			SyncReason: row.SyncReason,
			Count:      int(row.N),
		})
	}
	return out, nil
}

// SavedForExport lists up to limit of the user's saved documents after the
// cursor, ordered by (created_at, id).
func (r *Documents) SavedForExport(ctx context.Context, user docsbot.UserID, after docsbot.ExportCursor, limit int) ([]docsbot.Document, error) {
	uid, err := parseUUID(string(user))
	if err != nil {
		return nil, err
	}
	afterID, afterAt, err := exportCursor(after)
	if err != nil {
		return nil, err
	}
	rows, err := r.q.ListSavedDocumentsForExport(ctx, ListSavedDocumentsForExportParams{
		UserID: uid, AfterID: afterID, AfterCreatedAt: afterAt, Lim: int32(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("list saved for export: %w", err)
	}
	return toDocuments(rows), nil
}

// CountSavedAfter counts the user's saved documents after the cursor.
func (r *Documents) CountSavedAfter(ctx context.Context, user docsbot.UserID, after docsbot.ExportCursor) (int, error) {
	uid, err := parseUUID(string(user))
	if err != nil {
		return 0, err
	}
	afterID, afterAt, err := exportCursor(after)
	if err != nil {
		return 0, err
	}
	n, err := r.q.CountSavedDocumentsForExport(ctx, CountSavedDocumentsForExportParams{
		UserID: uid, AfterID: afterID, AfterCreatedAt: afterAt,
	})
	if err != nil {
		return 0, fmt.Errorf("count saved for export: %w", err)
	}
	return int(n), nil
}

// exportCursor turns the cursor into query parameters; the zero cursor is null.
func exportCursor(c docsbot.ExportCursor) (pgtype.UUID, pgtype.Timestamptz, error) {
	if c.IsZero() {
		return pgtype.UUID{}, pgtype.Timestamptz{}, nil
	}
	id, err := parseUUID(string(c.ID))
	if err != nil {
		return pgtype.UUID{}, pgtype.Timestamptz{}, err
	}
	return id, pgtype.Timestamptz{Time: c.CreatedAt, Valid: true}, nil
}

// DeleteUserData deletes the user's reminders, documents, drive_folders, integrations,
// settings, events and feedback links, clears their acquisition source and first-start mark and soft-deletes the
// user, all in one transaction.
func (r *Documents) DeleteUserData(ctx context.Context, user docsbot.UserID) error {
	uid, err := parseUUID(string(user))
	if err != nil {
		return err
	}
	return inTx(ctx, r.pool, func(q *Queries, tx pgx.Tx) error {
		if _, err := q.LockUserActive(ctx, uid); err != nil {
			return fmt.Errorf("lock user: %w", err)
		}
		if err := r.jobs.CancelUserJobsTx(ctx, tx, user); err != nil {
			return fmt.Errorf("cancel user jobs: %w", err)
		}
		if err := q.DeleteUserOAuthStates(ctx, uid); err != nil {
			return fmt.Errorf("delete oauth states: %w", err)
		}
		// The documents' cascade would take them too; deleting them by owner
		// does not depend on it.
		if err := q.DeleteUserReminders(ctx, uid); err != nil {
			return fmt.Errorf("delete user reminders: %w", err)
		}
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
// a user without a settings row has it off.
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

// CloudBinding returns the user's chosen cloud with its connection; the zero
// Binding when none is chosen or the user is gone.
func (r *Documents) CloudBinding(ctx context.Context, user docsbot.UserID) (docsbot.Binding, error) {
	uid, err := parseUUID(string(user))
	if err != nil {
		return docsbot.Binding{}, err
	}
	row, err := r.q.GetCloudBinding(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return docsbot.Binding{}, nil
	}
	if err != nil {
		return docsbot.Binding{}, fmt.Errorf("get cloud binding: %w", err)
	}
	return docsbot.Binding{
		Provider: docsbot.Provider(row.Provider), Active: row.Active,
		Account: docsbot.AccountKey(row.AccountKey.String), Generation: row.Generation,
	}, nil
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
