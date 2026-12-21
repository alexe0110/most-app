package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// This file holds the Documents methods that change a row and queue a job in one
// transaction (the docsbot Syncs and Uploads ports).

// SetTitle renames the document. A document backed up to a copy the binding
// acts on (Binding.Acts) whose remote file is live also goes sync-pending and a
// sync job is queued in the same transaction; queued reports that. ErrNotFound
// if the user has no such document.
func (r *Documents) SetTitle(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, title string, cloud docsbot.Binding) (queued bool, err error) {
	docID, uid, err := ids(id, user)
	if err != nil {
		return false, err
	}
	err = inTx(ctx, r.pool, func(q *Queries, tx pgx.Tx) error {
		queued, err = q.UpdateDocumentTitle(ctx, UpdateDocumentTitleParams{
			ID: docID, UserID: uid, Title: title, Cloud: string(cloud.Cloud()), Account: string(cloud.Account),
		})
		if err != nil {
			return notFoundOr(err, "update document title")
		}
		if !queued {
			return nil
		}
		return r.jobs.InsertSync(ctx, tx, user, id)
	})
	return queued && err == nil, err
}

// SetCategory recategorizes the document, queuing a sync like SetTitle.
func (r *Documents) SetCategory(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, cat docsbot.Category, cloud docsbot.Binding) (queued bool, err error) {
	docID, uid, err := ids(id, user)
	if err != nil {
		return false, err
	}
	err = inTx(ctx, r.pool, func(q *Queries, tx pgx.Tx) error {
		queued, err = q.UpdateDocumentCategory(ctx, UpdateDocumentCategoryParams{
			ID: docID, UserID: uid, Category: string(cat), Cloud: string(cloud.Cloud()), Account: string(cloud.Account),
		})
		if err != nil {
			return notFoundOr(err, "update document category")
		}
		if !queued {
			return nil
		}
		return r.jobs.InsertSync(ctx, tx, user, id)
	})
	return queued && err == nil, err
}

// MarkBackedUp records a finished upload and, when meta_version moved since
// up.StartVersion, leaves the document sync-pending and queues a sync in the same
// transaction. up.Pages > 0 records the PDF's page count. The copy's account is
// the connection's at up.Generation. ErrNotFound if the document is gone,
// ErrBindingChanged (nothing written) if the connection got a new consent.
func (r *Documents) MarkBackedUp(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, up docsbot.BackedUp) (queued bool, err error) {
	docID, uid, err := ids(id, user)
	if err != nil {
		return false, err
	}
	err = inTx(ctx, r.pool, func(q *Queries, tx pgx.Tx) error {
		if err := lockCloudBinding(ctx, q, uid, true); err != nil {
			return err
		}
		expected := up.ExpectedStatus
		if expected == "" {
			expected = docsbot.BackupUploading
		}
		row, err := q.MarkDocumentBackedUpSync(ctx, MarkDocumentBackedUpSyncParams{
			ExpectedStatus: string(expected),
			ID:             docID,
			UserID:         uid,
			RemoteID:       pgtype.Text{String: up.RemoteID, Valid: true},
			BackupProvider: pgtype.Text{String: string(up.Provider), Valid: true},
			Generation:     up.Generation,
			StartVersion:   int32(up.StartVersion),
			PageCount:      pgtype.Int4{Int32: int32(up.Pages), Valid: up.Pages > 0},
			NeedsPlacement: up.NeedsPlacement,
		})
		if err != nil {
			return notFoundOr(err, "mark document backed up")
		}
		if row.Generation != up.Generation {
			return docsbot.ErrBindingChanged // rolls the update back
		}
		queued = up.NeedsPlacement || int(row.MetaVersion) != up.StartVersion
		if !queued {
			return nil
		}
		return r.jobs.InsertSync(ctx, tx, user, id)
	})
	return queued && err == nil, err
}

// ReplaceContent swaps the document's file and, for a document backed up to a
// copy the binding acts on (Binding.Acts), queues a sync in the same
// transaction. replaced is false when the update touched no row (gone,
// uploading, sync in flight or file missing).
func (r *Documents) ReplaceContent(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, in docsbot.IncomingFile, cloud docsbot.Binding) (replaced bool, err error) {
	docID, uid, err := ids(id, user)
	if err != nil {
		return false, err
	}
	err = inTx(ctx, r.pool, func(q *Queries, tx pgx.Tx) error {
		queued, err := q.ReplaceDocumentContent(ctx, ReplaceDocumentContentParams{
			Cloud:          string(cloud.Cloud()),
			Account:        string(cloud.Account),
			Kind:           string(in.Kind),
			ID:             docID,
			UserID:         uid,
			TgFileID:       in.FileID,
			TgFileUniqueID: in.FileUniqueID,
			FileSize:       pgtype.Int8{Int64: in.FileSize, Valid: in.FileSize > 0},
			MimeType:       pgtype.Text{String: in.MIME, Valid: in.MIME != ""},
			PageCount:      int32(in.PageCount),
			ImageWidth:     int32(in.Width),
			ImageHeight:    int32(in.Height),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if isUniqueViolation(err) {
			return docsbot.ErrDuplicateFile
		}
		if err != nil {
			return fmt.Errorf("replace document content: %w", err)
		}
		replaced = true
		if !queued {
			return nil
		}
		return r.jobs.InsertSync(ctx, tx, user, id)
	})
	return replaced && err == nil, err
}

// EnqueueSync marks a backed-up document sync-pending and queues a sync in the
// same transaction. A document that is gone, not backed up or missing in the cloud
// queues nothing.
func (r *Documents) EnqueueSync(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID) error {
	docID, uid, err := ids(id, user)
	if err != nil {
		return err
	}
	return inTx(ctx, r.pool, func(q *Queries, tx pgx.Tx) error {
		if err := lockCloudBinding(ctx, q, uid, true); err != nil {
			return err
		}
		n, err := q.MarkSyncPending(ctx, MarkSyncPendingParams{ID: docID, UserID: uid})
		if err != nil {
			return fmt.Errorf("mark sync pending: %w", err)
		}
		if n == 0 {
			return nil
		}
		return r.jobs.InsertSync(ctx, tx, user, id)
	})
}

// RetrySync moves a failed sync back to pending and queues it in the same
// transaction. It reports false when the sync was not failed.
func (r *Documents) RetrySync(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID) (queued bool, err error) {
	docID, uid, err := ids(id, user)
	if err != nil {
		return false, err
	}
	err = inTx(ctx, r.pool, func(q *Queries, tx pgx.Tx) error {
		n, err := q.ClaimSyncFailed(ctx, ClaimSyncFailedParams{ID: docID, UserID: uid})
		if err != nil {
			return fmt.Errorf("claim failed sync: %w", err)
		}
		if n == 0 {
			return nil
		}
		queued = true
		return r.jobs.InsertSync(ctx, tx, user, id)
	})
	return queued && err == nil, err
}

// DeleteDocument deletes the document row and reports, under the row lock, what
// its cloud copy was. A live remote file the binding acts on (Binding.Acts) is
// trashed by a job queued in the same transaction, which carries the copy's
// account; a live file anywhere else stays, and the result tells that, naming
// the row's cloud and whether it is another account of the active one.
// ErrNotFound if the user has no such document.
func (r *Documents) DeleteDocument(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, cloud docsbot.Binding) (docsbot.Deleted, error) {
	docID, uid, err := ids(id, user)
	if err != nil {
		return docsbot.Deleted{}, err
	}
	var deleted docsbot.Deleted
	err = inTx(ctx, r.pool, func(q *Queries, tx pgx.Tx) error {
		if err := lockCloudBinding(ctx, q, uid, false); err != nil {
			return err
		}
		row, err := q.DeleteDocumentReturning(ctx, DeleteDocumentReturningParams{ID: docID, UserID: uid})
		if err != nil {
			return notFoundOr(err, "delete document")
		}
		if row.SyncReason.String == docsbot.SyncReasonInFlight || row.SyncReason.String == docsbot.SyncReasonUncertain ||
			row.BackupStatus == string(docsbot.BackupUploading) || row.BackupReason.String == string(docsbot.BackupReasonUncertain) {
			deleted = docsbot.Deleted{RemoteKept: true, Provider: docsbot.Provider(row.BackupProvider.String), Unconfirmed: true}
			return nil
		}
		if docsbot.BackupReason(row.BackupReason.String).Manual() {
			provider := docsbot.Provider(row.BackupProvider.String)
			if provider == "" && docsbot.BackupReason(row.BackupReason.String) != docsbot.BackupReasonUncertain {
				provider = docsbot.ProviderYandex
			}
			deleted = docsbot.Deleted{RemoteKept: true, Provider: provider}
			return nil
		}
		// remote_id and backup_provider are set together (a check constraint), so
		// a remote id implies its cloud.
		live := row.BackupStatus == string(docsbot.BackupBackedUp) && row.RemoteID.Valid &&
			row.RemoteID.String != "" && row.SyncStatus != string(docsbot.SyncMissing)
		if !live {
			return nil
		}
		provider := docsbot.Provider(row.BackupProvider.String)
		held := docsbot.Document{BackupProvider: provider, BackupAccount: docsbot.AccountKey(row.BackupAccount.String)}
		if !cloud.Acts(held) {
			other := cloud.Active && cloud.Copy(held) == docsbot.CopyOtherAccount
			deleted = docsbot.Deleted{RemoteKept: true, Provider: provider, OtherAccount: other}
			return nil
		}
		file := docsbot.RemoteRef{DocID: id, RemoteID: row.RemoteID.String, Account: held.BackupAccount}
		return r.jobs.InsertTrash(docsbot.WithBinding(ctx, cloud), tx, user, provider, file)
	})
	if err != nil {
		return docsbot.Deleted{}, err
	}
	return deleted, nil
}

// RequeueSync inserts the sync job only, without touching the document, so the
// stuck clock keeps running.
func (r *Documents) RequeueSync(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID) error {
	return inTx(ctx, r.pool, func(q *Queries, tx pgx.Tx) error {
		uid, err := parseUUID(string(user))
		if err != nil {
			return err
		}
		if err := lockCloudBinding(ctx, q, uid, true); err != nil {
			return err
		}
		return r.jobs.InsertSync(ctx, tx, user, id)
	})
}

// SaveChosen saves a pending document under the chosen category and writes the
// automatic title and backup outcome that go with it in the same transaction, so
// a failed job insert leaves the document pending and its title unused for the
// next tap. The owner lock comes first, as in Admit: one user's saves pick
// automatic titles one at a time. title is the document's title after the save.
// saved is false when the document was not pending, or its owner is gone.
func (r *Documents) SaveChosen(ctx context.Context, c docsbot.SaveChoice) (title string, saved bool, err error) {
	docID, uid, err := ids(c.ID, c.User)
	if err != nil {
		return "", false, err
	}
	err = inTx(ctx, r.pool, func(q *Queries, tx pgx.Tx) error {
		if err := lockOwner(ctx, q, uid); errors.Is(err, docsbot.ErrNotFound) {
			return nil // deletion removed the user's documents with the user
		} else if err != nil {
			return err
		}
		stored, err := q.SaveDocumentCategory(ctx, SaveDocumentCategoryParams{ID: docID, UserID: uid, Category: string(c.Category)})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // not pending: already saved, or gone
		}
		if err != nil {
			return fmt.Errorf("save document category: %w", err)
		}
		saved, title = true, stored
		// The caller saw a blank title before the transaction; a title written
		// since (album numbering, a rename) wins over the automatic one.
		if c.TitleBase != "" && strings.TrimSpace(stored) == "" {
			if title, err = setAutoTitle(ctx, q, c, docID, uid); err != nil {
				return err
			}
		}
		return r.applyBackup(ctx, q, tx, c, docID, uid)
	})
	if err != nil || !saved {
		return "", false, err
	}
	return title, true, nil
}

// setAutoTitle gives a document just saved under c.Category the first automatic
// title from c.TitleBase that the user's saved documents there do not use. The
// caller holds the owner lock and the document's row, so no parallel save picks
// the same title and no other writer retitles the document meanwhile.
func setAutoTitle(ctx context.Context, q *Queries, c docsbot.SaveChoice, docID, uid pgtype.UUID) (string, error) {
	taken, err := q.TakenAutoTitles(ctx, TakenAutoTitlesParams{
		UserID: uid, Category: string(c.Category), Candidates: docsbot.AutoTitleCandidates(c.TitleBase),
	})
	if err != nil {
		return "", fmt.Errorf("taken auto titles: %w", err)
	}
	title := docsbot.PickAutoTitle(c.TitleBase, c.ID, taken)
	// No cloud: a document saved a moment ago cannot be backed up yet, so there
	// is no remote file for a sync to rename.
	if _, err := q.UpdateDocumentTitle(ctx, UpdateDocumentTitleParams{ID: docID, UserID: uid, Title: title, Cloud: ""}); err != nil {
		return "", notFoundOr(err, "set automatic title")
	}
	return title, nil
}

// applyBackup writes the backup outcome of a saved choice: nothing for None, the
// too_large status, or pending together with the upload job.
func (r *Documents) applyBackup(ctx context.Context, q *Queries, tx pgx.Tx, c docsbot.SaveChoice, docID, uid pgtype.UUID) error {
	switch c.Backup {
	case docsbot.BackupNone:
		return nil
	case docsbot.BackupTooLarge, docsbot.BackupPending:
		err := q.UpdateDocumentBackupStatus(ctx, UpdateDocumentBackupStatusParams{ID: docID, UserID: uid, BackupStatus: string(c.Backup)})
		if err != nil {
			return fmt.Errorf("set backup status: %w", err)
		}
		if c.Backup == docsbot.BackupTooLarge {
			return nil
		}
		// A live job for a document that was pending a moment ago cannot exist; if
		// one does, it will upload this document, so the insert is not rolled back.
		err = r.insertBoundUpload(ctx, q, tx, c.User, c.ID, uid)
		return err
	default:
		return fmt.Errorf("save chosen: unsupported backup status %q", c.Backup)
	}
}

// RequeueUpload inserts the upload job only, unique by args among live states,
// and does not touch the document, so a live job dedups to a no-op and the
// stuck-since clock (updated_at) is preserved.
func (r *Documents) RequeueUpload(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID) error {
	uid, err := parseUUID(string(user))
	if err != nil {
		return err
	}
	return inTx(ctx, r.pool, func(q *Queries, tx pgx.Tx) error {
		if err := lockOwner(ctx, q, uid); err != nil {
			return err
		}
		if err := lockCloudBinding(ctx, q, uid, true); err != nil {
			return err
		}
		err := r.insertBoundUpload(ctx, q, tx, user, id, uid)
		return err
	})
}

func (r *Documents) insertBoundUpload(ctx context.Context, q *Queries, tx pgx.Tx, user docsbot.UserID, id docsbot.DocumentID, uid pgtype.UUID) error {
	row, err := q.GetCloudBinding(ctx, uid)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("read upload target: %w", err)
	}
	b := docsbot.Binding{Provider: docsbot.Provider(row.Provider), Active: row.Active, Account: docsbot.AccountKey(row.AccountKey.String), Generation: row.Generation}
	_, err = r.jobs.InsertUpload(docsbot.WithBinding(ctx, b), tx, user, id)
	return err
}
