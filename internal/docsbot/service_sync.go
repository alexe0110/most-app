package docsbot

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/alexe0110/most-app/internal/platform/admission"
)

// SyncResult is the outcome of a cloud sync attempt.
type SyncResult struct {
	Doc Document
	// Noop true means there was nothing to do (document gone, not backed up, or
	// already in sync); the worker finishes silently.
	Noop bool
	// Missing true means the remote file is gone; the document is now sync_status
	// missing and the user can re-upload it.
	Missing bool
	// Manual means the bot left the remote file unchanged for the user to inspect.
	Manual bool
}

// SyncRemote makes the cloud file match the document row: content (when dirty),
// category folder and name. It is the storage_sync worker's use case, idempotent
// and safe to retry. A revoked grant returns ErrStorageRevoked; other errors are
// returned for retry. A document outside the user's chosen cloud is never
// touched: its sync fails as with a disconnected cloud.
func (s *Service) SyncRemote(ctx context.Context, user UserID, id DocumentID) (SyncResult, error) {
	doc, err := s.repo.DocumentByID(ctx, user, id)
	if errors.Is(err, ErrNotFound) {
		return SyncResult{Noop: true}, nil
	}
	if err != nil {
		return SyncResult{}, fmt.Errorf("load document: %w", err)
	}
	if doc.BackupStatus != BackupBackedUp || doc.RemoteID == "" || doc.SyncStatus == SyncMissing ||
		(doc.SyncStatus == SyncFailed && doc.SyncReason == SyncReasonManual) ||
		(doc.SyncStatus == SyncOK && !doc.ContentDirty) {
		return SyncResult{Doc: doc, Noop: true}, nil
	}

	provider, storage, err := s.chosen(ctx, user)
	if err != nil {
		return SyncResult{}, err
	}
	if provider == "" || doc.BackupProvider != provider {
		return s.syncFailed(ctx, user, doc, ErrStorageDisconnected)
	}
	remoteID, err := s.pushToRemote(ctx, user, storage, doc)
	if err != nil {
		return s.syncFailed(ctx, user, doc, err)
	}
	return s.finishSync(ctx, user, doc, remoteID)
}

// syncFailed records what a failed push means for the document; errors that
// may pass are returned for retry.
func (s *Service) syncFailed(ctx context.Context, user UserID, doc Document, err error) (SyncResult, error) {
	switch {
	case errors.Is(err, ErrRemoteMissing):
		if serr := s.repo.SetSyncStatus(ctx, user, doc.ID, SyncMissing, ""); serr != nil {
			return SyncResult{}, fmt.Errorf("mark sync missing: %w", serr)
		}
		doc.SyncStatus = SyncMissing
		return SyncResult{Doc: doc, Missing: true}, nil
	case errors.Is(err, ErrStorageRevoked):
		return SyncResult{}, ErrStorageRevoked
	case errors.Is(err, ErrStorageManual), doc.BackupProvider == ProviderYandex && errors.Is(err, ErrStorageFull):
		change := SyncTransition{RemoteID: doc.RemoteID, MetaVersion: doc.MetaVersion, From: doc.SyncStatus, To: SyncFailed, Reason: SyncReasonManual}
		won, err := s.repo.TransitionSyncStatus(ctx, user, doc.ID, change)
		if err != nil {
			return SyncResult{}, fmt.Errorf("mark sync for manual recovery: %w", err)
		}
		if !won {
			return SyncResult{Noop: true}, nil
		}
		doc.SyncStatus, doc.SyncReason = SyncFailed, SyncReasonManual
		return SyncResult{Doc: doc, Manual: true}, nil
	case errors.Is(err, ErrStorageDisconnected):
		if serr := s.repo.SetSyncStatus(ctx, user, doc.ID, SyncFailed, ""); serr != nil {
			return SyncResult{}, fmt.Errorf("mark sync failed: %w", serr)
		}
		doc.SyncStatus = SyncFailed
		return SyncResult{Doc: doc, Noop: true}, nil
	default:
		return SyncResult{}, err
	}
}

// finishSync records a pushed sync with the remote file's current id. When the
// row changed meanwhile it still stores the id, since the file has moved
// anyway, and runs the sync again for the newer state.
func (s *Service) finishSync(ctx context.Context, user UserID, doc Document, remoteID string) (SyncResult, error) {
	won, err := s.repo.MarkSynced(ctx, user, doc.ID, doc.MetaVersion, remoteID)
	if err != nil {
		return SyncResult{}, fmt.Errorf("mark synced: %w", err)
	}
	if won {
		doc.SyncStatus, doc.ContentDirty, doc.RemoteID = SyncOK, false, remoteID
		return SyncResult{Doc: doc}, nil
	}
	if remoteID != doc.RemoteID {
		if err := s.repo.SetRemoteID(ctx, user, doc.ID, doc.BackupProvider, remoteID); err != nil {
			return SyncResult{}, fmt.Errorf("set remote id: %w", err)
		}
	}
	// Run again for the newer state, unless the document is gone or no longer
	// backed up.
	cur, err := s.repo.DocumentByID(ctx, user, doc.ID)
	if errors.Is(err, ErrNotFound) {
		return SyncResult{Doc: doc, Noop: true}, nil
	}
	if err != nil {
		return SyncResult{}, fmt.Errorf("reload document: %w", err)
	}
	if cur.BackupStatus == BackupBackedUp {
		if err := s.syncs.EnqueueSync(ctx, user, doc.ID); err != nil {
			return SyncResult{}, fmt.Errorf("enqueue sync: %w", err)
		}
	}
	return SyncResult{Doc: cur}, nil
}

// pushToRemote applies the document's content, folder and name to the remote
// file and returns the file's current remote id.
func (s *Service) pushToRemote(ctx context.Context, user UserID, storage Storage, doc Document) (string, error) {
	to := remotePlacement(doc)
	var replaced ReplacementResult
	if doc.ContentDirty {
		ctx, release, err := s.media.Acquire(ctx, string(user), admission.Single)
		if err != nil {
			return "", err
		}
		defer release()
		data, mime, err := s.files.Download(ctx, doc.TgFileID)
		if err != nil {
			return "", fmt.Errorf("download file: %w", err)
		}
		r := Replacement{DocID: to.DocID, RemoteID: to.RemoteID, MIME: mime, Data: data, Category: to.Category, Name: to.Name}
		if replaced, err = storage.Replace(ctx, user, r); err != nil {
			return "", fmt.Errorf("replace remote content: %w", err)
		}
	}
	remoteID := replaced.RemoteID
	if !replaced.Placed {
		var err error
		remoteID, err = storage.Place(ctx, user, to)
		if err != nil {
			return "", fmt.Errorf("place remote file: %w", err)
		}
	}
	if remoteID == "" {
		// Storing it would detach the row from its file; a retry asks again.
		return "", errors.New("place remote file: empty remote id")
	}
	return remoteID, nil
}

func remotePlacement(doc Document) Placement {
	return Placement{DocID: string(doc.ID), RemoteID: doc.RemoteID, Category: doc.Category, Name: RemoteName(doc.Title, doc.MIME, doc.Kind)}
}

// MarkSyncFailed records a terminal sync failure; reason is "" or SyncReasonRevoked.
func (s *Service) MarkSyncFailed(ctx context.Context, user UserID, id DocumentID, reason string) error {
	if err := s.repo.SetSyncStatus(ctx, user, id, SyncFailed, reason); err != nil {
		return fmt.Errorf("mark sync failed: %w", err)
	}
	return nil
}

// RetrySync re-queues a failed sync. Any other state or a foreign document
// returns ErrNotRetryable.
func (s *Service) RetrySync(ctx context.Context, user UserID, id DocumentID) error {
	queued, err := s.syncs.RetrySync(ctx, user, id)
	if err != nil {
		return fmt.Errorf("retry sync: %w", err)
	}
	if !queued {
		return ErrNotRetryable
	}
	return nil
}

// TrashRemote moves a deleted document's file in provider to the trash. It is
// the storage_trash worker's use case; a file that is already gone counts as
// done. A file in a cloud the user no longer chose is left there, as with no
// cloud at all: ErrStorageDisconnected, so the user is told the file stays. The
// user has moved on from that cloud, and its grant is not ours to use. An empty
// provider (a job queued before documents had one) is Google Drive.
func (s *Service) TrashRemote(ctx context.Context, user UserID, provider Provider, file RemoteRef) error {
	if provider == "" {
		provider = ProviderGoogle
	}
	if provider == ProviderYandex && file.DocID == "" {
		return ErrStorageManual
	}
	chosen, storage, err := s.chosen(ctx, user)
	if err != nil {
		return err
	}
	if storage == nil || provider != chosen {
		return ErrStorageDisconnected
	}
	err = storage.Trash(ctx, user, file)
	if err != nil && !errors.Is(err, ErrRemoteMissing) {
		return err
	}
	return nil
}

// sweepStuckSyncs recovers syncs left pending (a worker died, or failing the
// sync failed on the last attempt): requeue them, and fail the ones stuck for too
// long. Requeueing leaves updated_at alone, so the clock keeps running.
func (s *Service) sweepStuckSyncs(ctx context.Context, now time.Time, res SweepResult) (SweepResult, error) {
	rows, err := s.repo.StuckSyncs(ctx, now.Add(-sweepStaleAfter), sweepBatch)
	if err != nil {
		return res, fmt.Errorf("list stuck syncs: %w", err)
	}
	for _, r := range rows {
		if now.Sub(r.UpdatedAt) >= sweepFailAfter {
			if err := s.repo.SetSyncStatus(ctx, r.User, r.ID, SyncFailed, ""); err != nil {
				return res, fmt.Errorf("fail stuck sync: %w", err)
			}
			res.SyncsFailed++
			continue
		}
		if err := s.syncs.RequeueSync(ctx, r.User, r.ID); err != nil {
			return res, fmt.Errorf("requeue stuck sync: %w", err)
		}
		res.SyncsRequeued++
	}
	return res, nil
}
