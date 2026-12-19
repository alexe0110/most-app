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

// needsSync reports whether the update left a document backed up to cloud
// sync-pending. A document in another cloud is never synced.
func needsSync(cloud docsbot.Provider, backup, sync string, provider pgtype.Text) bool {
	return cloud != "" && provider.String == string(cloud) &&
		backup == string(docsbot.BackupBackedUp) && sync == string(docsbot.SyncPending)
}

// SetTitle renames the document. A document backed up to cloud (the active
// cloud, "" for none) whose remote file is live also goes sync-pending and a sync
// job is queued in the same transaction; queued reports that. ErrNotFound if the
// user has no such document.
func (r *Documents) SetTitle(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, title string, cloud docsbot.Provider) (queued bool, err error) {
	docID, uid, err := ids(id, user)
	if err != nil {
		return false, err
	}
	err = inTx(ctx, r.pool, func(q *Queries, tx pgx.Tx) error {
		row, err := q.UpdateDocumentTitle(ctx, UpdateDocumentTitleParams{ID: docID, UserID: uid, Title: title, Cloud: string(cloud)})
		if err != nil {
			return notFoundOr(err, "update document title")
		}
		queued = needsSync(cloud, row.BackupStatus, row.SyncStatus, row.BackupProvider)
		if !queued {
			return nil
		}
		return r.jobs.InsertSync(ctx, tx, user, id)
	})
	return queued && err == nil, err
}

// SetCategory recategorizes the document, queuing a sync like SetTitle.
func (r *Documents) SetCategory(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, cat docsbot.Category, cloud docsbot.Provider) (queued bool, err error) {
	docID, uid, err := ids(id, user)
	if err != nil {
		return false, err
	}
	err = inTx(ctx, r.pool, func(q *Queries, tx pgx.Tx) error {
		row, err := q.UpdateDocumentCategory(ctx, UpdateDocumentCategoryParams{ID: docID, UserID: uid, Category: string(cat), Cloud: string(cloud)})
		if err != nil {
			return notFoundOr(err, "update document category")
		}
		queued = needsSync(cloud, row.BackupStatus, row.SyncStatus, row.BackupProvider)
		if !queued {
			return nil
		}
		return r.jobs.InsertSync(ctx, tx, user, id)
	})
	return queued && err == nil, err
}

// MarkBackedUp records a finished upload and, when meta_version moved since
// up.StartVersion, leaves the document sync-pending and queues a sync in the same
// transaction. up.Pages > 0 records the PDF's page count. ErrNotFound if the
// document is gone.
func (r *Documents) MarkBackedUp(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, up docsbot.BackedUp) (queued bool, err error) {
	docID, uid, err := ids(id, user)
	if err != nil {
		return false, err
	}
	err = inTx(ctx, r.pool, func(q *Queries, tx pgx.Tx) error {
		version, err := q.MarkDocumentBackedUpSync(ctx, MarkDocumentBackedUpSyncParams{
			ID:             docID,
			UserID:         uid,
			RemoteID:       pgtype.Text{String: up.RemoteID, Valid: true},
			BackupProvider: pgtype.Text{String: string(up.Provider), Valid: true},
			StartVersion:   int32(up.StartVersion),
			PageCount:      pgtype.Int4{Int32: int32(up.Pages), Valid: up.Pages > 0},
			NeedsPlacement: up.NeedsPlacement,
		})
		if err != nil {
			return notFoundOr(err, "mark document backed up")
		}
		queued = up.NeedsPlacement || int(version) != up.StartVersion
		if !queued {
			return nil
		}
		return r.jobs.InsertSync(ctx, tx, user, id)
	})
	return queued && err == nil, err
}

// ReplaceContent swaps the document's file and, for a document backed up to
// cloud (the active cloud, "" for none), queues a sync in the same transaction.
// replaced is false when the update touched no row (gone, uploading, sync in
// flight or file missing).
func (r *Documents) ReplaceContent(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, in docsbot.IncomingFile, cloud docsbot.Provider) (replaced bool, err error) {
	docID, uid, err := ids(id, user)
	if err != nil {
		return false, err
	}
	err = inTx(ctx, r.pool, func(q *Queries, tx pgx.Tx) error {
		row, err := q.ReplaceDocumentContent(ctx, ReplaceDocumentContentParams{
			Cloud:          string(cloud),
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
		if cloud == "" || row.BackupProvider.String != string(cloud) || row.BackupStatus != string(docsbot.BackupBackedUp) {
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
// its cloud copy was. A live remote file in cloud (the active cloud, "" for
// none) is trashed by a job queued in the same transaction; a live file anywhere
// else stays, and the result tells that, naming the row's cloud. ErrNotFound if
// the user has no such document.
func (r *Documents) DeleteDocument(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, cloud docsbot.Provider) (docsbot.Deleted, error) {
	docID, uid, err := ids(id, user)
	if err != nil {
		return docsbot.Deleted{}, err
	}
	var deleted docsbot.Deleted
	err = inTx(ctx, r.pool, func(q *Queries, tx pgx.Tx) error {
		row, err := q.DeleteDocumentReturning(ctx, DeleteDocumentReturningParams{ID: docID, UserID: uid})
		if err != nil {
			return notFoundOr(err, "delete document")
		}
		if docsbot.BackupReason(row.BackupReason.String).Manual() {
			deleted = docsbot.Deleted{RemoteKept: true, Provider: docsbot.ProviderYandex}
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
		if cloud == "" || provider != cloud {
			deleted = docsbot.Deleted{RemoteKept: true, Provider: provider}
			return nil
		}
		file := docsbot.RemoteRef{DocID: id, RemoteID: row.RemoteID.String}
		return r.jobs.InsertTrash(ctx, tx, user, provider, file)
	})
	if err != nil {
		return docsbot.Deleted{}, err
	}
	return deleted, nil
}

// RequeueSync inserts the sync job only, without touching the document, so the
// stuck clock keeps running.
func (r *Documents) RequeueSync(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID) error {
	return inTx(ctx, r.pool, func(_ *Queries, tx pgx.Tx) error {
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
		_, err = r.jobs.InsertUpload(ctx, tx, c.User, c.ID)
		return err
	default:
		return fmt.Errorf("save chosen: unsupported backup status %q", c.Backup)
	}
}

// RequeueUpload inserts the upload job only, unique by args among live states,
// and does not touch the document, so a live job dedups to a no-op and the
// stuck-since clock (updated_at) is preserved.
func (r *Documents) RequeueUpload(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID) error {
	return inTx(ctx, r.pool, func(_ *Queries, tx pgx.Tx) error {
		_, err := r.jobs.InsertUpload(ctx, tx, user, id)
		return err
	})
}
