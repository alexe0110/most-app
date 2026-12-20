package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// This file holds the backup and sync status operations of Documents that queue no job.

// SetBackupStatus updates the cloud upload status.
func (r *Documents) SetBackupStatus(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, s docsbot.BackupStatus) error {
	docID, uid, err := ids(id, user)
	if err != nil {
		return err
	}
	if err := r.cloudWrite(ctx, uid, false, func(q *Queries) error {
		return q.UpdateDocumentBackupStatus(ctx, UpdateDocumentBackupStatusParams{ID: docID, UserID: uid, BackupStatus: string(s)})
	}); err != nil {
		return fmt.Errorf("update backup status: %w", err)
	}
	return nil
}

// FailBackup marks the upload failed and stores why (a docsbot.BackupReason*).
func (r *Documents) FailBackup(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, reason docsbot.BackupReason) error {
	docID, uid, err := ids(id, user)
	if err != nil {
		return err
	}
	if err := r.cloudWrite(ctx, uid, false, func(q *Queries) error {
		return q.FailDocumentBackup(ctx, FailDocumentBackupParams{ID: docID, UserID: uid, BackupReason: pgtype.Text{String: string(reason), Valid: reason != ""}})
	}); err != nil {
		return fmt.Errorf("fail document backup: %w", err)
	}
	return nil
}

// MarkUploading sets the status to uploading without touching updated_at, so
// the sweeper's 24h backstop counts from enqueue time.
func (r *Documents) MarkUploading(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID) error {
	docID, uid, err := ids(id, user)
	if err != nil {
		return err
	}
	if err := r.cloudWrite(ctx, uid, false, func(q *Queries) error {
		return q.MarkDocumentUploading(ctx, MarkDocumentUploadingParams{ID: docID, UserID: uid})
	}); err != nil {
		return fmt.Errorf("mark document uploading: %w", err)
	}
	return nil
}

// ReserveIndependent records the exact locator under the active account fence.
func (r *Documents) ReserveIndependent(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, attempt docsbot.IndependentReservation) (bool, error) {
	docID, uid, err := ids(id, user)
	if err != nil {
		return false, err
	}
	b, ok := docsbot.ExpectedBinding(ctx)
	if !ok || b.Provider != docsbot.ProviderYandex || b.Account == "" {
		return false, docsbot.ErrBindingChanged
	}
	var n int64
	err = r.cloudWrite(ctx, uid, true, func(q *Queries) error {
		var err error
		n, err = q.ReserveIndependentUpload(ctx, ReserveIndependentUploadParams{ID: docID, UserID: uid, Locator: attempt.Locator, Account: string(b.Account), Version: int32(attempt.Version)})
		return err
	})
	return n > 0 && err == nil, err
}

// FinishIndependent changes only the reserved attempt, still under its fence.
func (r *Documents) FinishIndependent(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, result docsbot.IndependentResult) error {
	docID, uid, err := ids(id, user)
	if err != nil {
		return err
	}
	return r.cloudWrite(ctx, uid, false, func(q *Queries) error {
		_, err := q.FinishIndependentUpload(ctx, FinishIndependentUploadParams{ID: docID, UserID: uid, Locator: result.Locator, Reason: string(result.Reason), Pages: int32(result.Pages), Version: int32(result.Version)})
		return err
	})
}

// StuckUploads lists pending/uploading saved documents last touched before
// olderThan, for users with an active storage integration.
func (r *Documents) StuckUploads(ctx context.Context, olderThan time.Time, limit int) ([]docsbot.StuckUpload, error) {
	rows, err := r.q.StuckUploads(ctx, StuckUploadsParams{
		OlderThan: pgtype.Timestamptz{Time: olderThan, Valid: true},
		Lim:       int32(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("stuck uploads: %w", err)
	}
	out := make([]docsbot.StuckUpload, 0, len(rows))
	for _, row := range rows {
		out = append(out, docsbot.StuckUpload{
			User:      docsbot.UserID(row.UserID.String()),
			ID:        docsbot.DocumentID(row.ID.String()),
			UpdatedAt: row.UpdatedAt.Time,
			Binding:   &docsbot.Binding{Provider: docsbot.Provider(row.Provider), Generation: row.Generation, Account: docsbot.AccountKey(row.AccountKey.String), Active: true},
		})
	}
	return out, nil
}

// StuckSyncs lists backed-up documents whose sync has been pending since before
// olderThan, for users with an active storage integration.
func (r *Documents) StuckSyncs(ctx context.Context, olderThan time.Time, limit int) ([]docsbot.StuckUpload, error) {
	rows, err := r.q.StuckSyncs(ctx, StuckSyncsParams{
		OlderThan: pgtype.Timestamptz{Time: olderThan, Valid: true},
		Lim:       int32(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("stuck syncs: %w", err)
	}
	out := make([]docsbot.StuckUpload, 0, len(rows))
	for _, row := range rows {
		out = append(out, docsbot.StuckUpload{
			User:      docsbot.UserID(row.UserID.String()),
			ID:        docsbot.DocumentID(row.ID.String()),
			UpdatedAt: row.UpdatedAt.Time,
			Binding:   &docsbot.Binding{Provider: docsbot.Provider(row.Provider), Generation: row.Generation, Account: docsbot.AccountKey(row.AccountKey.String), Active: true},
		})
	}
	return out, nil
}

// MarkSynced records a finished sync and the remote file's current id if the
// document is unchanged since version.
func (r *Documents) MarkSynced(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, version int, remoteID string) (bool, error) {
	docID, uid, err := ids(id, user)
	if err != nil {
		return false, err
	}
	var n int64
	err = r.cloudWrite(ctx, uid, true, func(q *Queries) error {
		var err error
		n, err = q.MarkSynced(ctx, MarkSyncedParams{
			ID: docID, UserID: uid, MetaVersion: int32(version), RemoteID: pgtype.Text{String: remoteID, Valid: true},
		})
		return err
	})
	if err != nil {
		return false, fmt.Errorf("mark synced: %w", err)
	}
	return n > 0, nil
}

// SetRemoteID stores the remote file's current id while the document is backed
// up to provider.
func (r *Documents) SetRemoteID(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, provider docsbot.Provider, remoteID string) error {
	docID, uid, err := ids(id, user)
	if err != nil {
		return err
	}
	err = r.cloudWrite(ctx, uid, true, func(q *Queries) error {
		return q.SetRemoteID(ctx, SetRemoteIDParams{
			ID: docID, UserID: uid,
			BackupProvider: pgtype.Text{String: string(provider), Valid: true},
			RemoteID:       pgtype.Text{String: remoteID, Valid: true},
		})
	})
	if err != nil {
		return fmt.Errorf("set remote id: %w", err)
	}
	return nil
}

// SetSyncStatus sets sync_status and sync_reason ("" clears the reason).
func (r *Documents) SetSyncStatus(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, s docsbot.SyncStatus, reason string) error {
	docID, uid, err := ids(id, user)
	if err != nil {
		return err
	}
	err = r.cloudWrite(ctx, uid, false, func(q *Queries) error {
		return q.SetSyncStatus(ctx, SetSyncStatusParams{
			ID: docID, UserID: uid, SyncStatus: string(s), SyncReason: pgtype.Text{String: reason, Valid: reason != ""},
		})
	})
	if err != nil {
		return fmt.Errorf("set sync status: %w", err)
	}
	return nil
}

// TransitionSyncStatus moves sync_status from -> to for a backed-up document and
// reports whether the row still had the from status and the checked remote file.
func (r *Documents) TransitionSyncStatus(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, change docsbot.SyncTransition) (bool, error) {
	docID, uid, err := ids(id, user)
	if err != nil {
		return false, err
	}
	var n int64
	err = r.cloudWrite(ctx, uid, true, func(q *Queries) error {
		var err error
		n, err = q.TransitionSyncStatus(ctx, TransitionSyncStatusParams{
			ID: docID, UserID: uid, FromStatus: string(change.From), ToStatus: string(change.To),
			RemoteID: pgtype.Text{String: change.RemoteID, Valid: true}, MetaVersion: int32(change.MetaVersion),
			Reason: pgtype.Text{String: change.Reason, Valid: change.Reason != ""}, Generation: change.Generation,
		})
		return err
	})
	if err != nil {
		return false, fmt.Errorf("transition sync status: %w", err)
	}
	return n > 0, nil
}

// BindCopy records the account that holds the document's unverified copy, only
// while the copy and the connection's generation are still b's.
func (r *Documents) BindCopy(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, b docsbot.CopyBinding) (bool, error) {
	docID, uid, err := ids(id, user)
	if err != nil {
		return false, err
	}
	var n int64
	err = r.cloudWrite(ctx, uid, true, func(q *Queries) error {
		var err error
		n, err = q.BindDocumentAccount(ctx, BindDocumentAccountParams{
			ID: docID, UserID: uid, Account: string(b.Account), Generation: b.Generation,
			RemoteID:       pgtype.Text{String: b.RemoteID, Valid: true},
			BackupProvider: pgtype.Text{String: string(b.Provider), Valid: true},
		})
		return err
	})
	if err != nil {
		return false, fmt.Errorf("bind document account: %w", err)
	}
	return n > 0, nil
}

// lockCloudBinding serializes a cloud result with consent, disconnect and
// deletion. The owner lock comes before the integration and document locks.
func lockCloudBinding(ctx context.Context, q *Queries, uid pgtype.UUID, requireActive bool) error {
	expected, ok := docsbot.ExpectedBinding(ctx)
	if !ok {
		return nil
	}
	if err := lockOwner(ctx, q, uid); err != nil {
		return err
	}
	chosen, err := q.GetStorageProvider(ctx, uid)
	if err != nil {
		return fmt.Errorf("read chosen cloud: %w", err)
	}
	if chosen != string(expected.Provider) {
		return docsbot.ErrBindingChanged
	}
	if chosen == "" {
		return nil
	}
	ig, err := q.LockIntegration(ctx, LockIntegrationParams{UserID: uid, Bot: docsbot.BotName, Provider: chosen})
	if errors.Is(err, pgx.ErrNoRows) && expected.Generation == 0 && !expected.Active && !requireActive {
		return nil
	}
	if err != nil {
		return fmt.Errorf("lock cloud connection: %w", err)
	}
	if ig.Generation != expected.Generation || (expected.Account != "" && ig.AccountKey.String != string(expected.Account)) ||
		(requireActive && ig.Status != "active") {
		return docsbot.ErrBindingChanged
	}
	return nil
}

func (r *Documents) cloudWrite(ctx context.Context, uid pgtype.UUID, requireActive bool, fn func(*Queries) error) error {
	if _, ok := docsbot.ExpectedBinding(ctx); !ok {
		return fn(r.q)
	}
	return inTx(ctx, r.pool, func(q *Queries, _ pgx.Tx) error {
		if err := lockCloudBinding(ctx, q, uid, requireActive); err != nil {
			return err
		}
		return fn(q)
	})
}
