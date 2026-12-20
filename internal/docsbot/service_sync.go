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
	Doc     Document
	Binding *Binding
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
// returned for retry. A document outside the user's chosen cloud, or in another
// account of it, is never touched: its sync fails as with a disconnected cloud.
// An unverified Google copy is changed only once its owner proved to be the
// connection's account.
func (s *Service) SyncRemote(ctx context.Context, user UserID, id DocumentID) (result SyncResult, resultErr error) {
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

	b, storage, err := s.binding(ctx, user)
	if err != nil {
		return SyncResult{}, err
	}
	defer func() { result.Binding = &b }()
	ctx = WithBinding(ctx, b)
	if b.Provider == "" || doc.BackupProvider != b.Provider || b.Copy(doc) == CopyOtherAccount {
		return s.syncFailed(ctx, user, b, doc, ErrStorageDisconnected)
	}
	if b.Provider == ProviderYandex && b.Copy(doc) != CopyOwn {
		if !b.Active {
			return s.syncFailed(ctx, user, b, doc, ErrStorageRevoked)
		}
		return s.syncFailed(ctx, user, b, doc, ErrStorageManual)
	}
	if needsProof(b, doc) {
		own, err := s.proveCopy(ctx, user, b, storage, doc)
		if err != nil {
			return s.syncFailed(ctx, user, b, doc, err)
		}
		if !own {
			return s.syncFailed(ctx, user, b, doc, ErrStorageDisconnected)
		}
		if b.Account == "" {
			current, _, err := s.binding(ctx, user)
			if err != nil {
				return SyncResult{}, err
			}
			if !current.Active || current.Generation != b.Generation || current.Provider != b.Provider {
				return SyncResult{}, ErrBindingChanged
			}
			b.Account = current.Account
		}
	}
	remoteID, err := s.pushToRemote(ctx, user, storage, b, doc)
	if err != nil {
		return s.syncFailed(ctx, user, b, doc, err)
	}
	return s.finishSync(ctx, user, doc, remoteID)
}

// syncFailed records what a failed push under b means for the document; errors
// that may pass are returned for retry.
func (s *Service) syncFailed(ctx context.Context, user UserID, b Binding, doc Document, err error) (SyncResult, error) {
	switch {
	case errors.Is(err, ErrRemoteMissing):
		won, err := s.transitionSync(ctx, user, b, doc, SyncMissing, "")
		if err != nil || !won {
			return SyncResult{Noop: err == nil}, err
		}
		doc.SyncStatus = SyncMissing
		return SyncResult{Doc: doc, Missing: true}, nil
	case errors.Is(err, ErrStorageRevoked):
		return SyncResult{}, ErrStorageRevoked
	case errors.Is(err, ErrStorageManual), errors.Is(err, ErrAccountUnknown), doc.BackupProvider == ProviderYandex && errors.Is(err, ErrStorageFull):
		won, err := s.transitionSync(ctx, user, b, doc, SyncFailed, SyncReasonManual)
		if err != nil || !won {
			return SyncResult{Noop: err == nil}, err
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

// transitionSync moves the document's sync status from the one read to to, only
// while nothing changed since and the connection is still at b's generation: a
// check made under one account never speaks for another.
func (s *Service) transitionSync(ctx context.Context, user UserID, b Binding, doc Document, to SyncStatus, reason string) (bool, error) {
	change := SyncTransition{
		RemoteID: doc.RemoteID, MetaVersion: doc.MetaVersion, From: doc.SyncStatus, To: to, Reason: reason,
		Generation: b.Generation,
	}
	won, err := s.repo.TransitionSyncStatus(ctx, user, doc.ID, change)
	if err != nil {
		return false, fmt.Errorf("transition sync status to %s: %w", to, err)
	}
	return won, nil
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
func (s *Service) pushToRemote(ctx context.Context, user UserID, storage Storage, b Binding, doc Document) (string, error) {
	to := remotePlacement(doc)
	to.Account = b.Account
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
// done. A file in a cloud the user no longer chose, or in another account of
// it, is left there, as with no cloud at all: ErrStorageDisconnected, so the
// user is told the file stays. The user has moved on from that cloud or
// account, and its grant is not ours to use. An unverified Google file is
// trashed only once its owner proved to be the connection's account. An empty
// provider (a job queued before documents had one) is Google Drive.
func (s *Service) TrashRemote(ctx context.Context, user UserID, provider Provider, file RemoteRef) error {
	if provider == "" {
		provider = ProviderGoogle
	}
	if provider == ProviderYandex && file.DocID == "" {
		return ErrStorageManual
	}
	b, storage, err := s.binding(ctx, user)
	if err != nil {
		return err
	}
	if expected, ok := ExpectedBinding(ctx); ok && (expected.Provider != b.Provider || expected.Generation != b.Generation) {
		return ErrBindingChanged
	}
	if !matchesQueuedCloud(ctx, b) {
		return ErrStorageDisconnected
	}
	if _, queued := ctx.Value(queuedCloudKey{}).(*CloudTarget); queued && provider == ProviderYandex {
		// Only verified Yandex copies are queued by DeleteDocument. Legacy jobs
		// carry no generation and no ownership proof.
		file.Account = b.Account
	}
	if storage == nil || provider != b.Provider || b.Classify(provider, file.Account) == CopyOtherAccount {
		return ErrStorageDisconnected
	}
	ctx = WithBinding(ctx, b)
	if provider == ProviderYandex && b.Classify(provider, file.Account) != CopyOwn {
		return ErrStorageManual
	}
	if provider == ProviderGoogle && b.Classify(provider, file.Account) == CopyUnverified {
		_, own, err := s.ownerProof(ctx, user, b, storage, file)
		if errors.Is(err, ErrRemoteMissing) {
			return nil
		}
		if err != nil {
			return err
		}
		if !own {
			return ErrStorageDisconnected
		}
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
		workCtx := ctx
		if r.Binding != nil {
			workCtx = WithBinding(ctx, *r.Binding)
		}
		if now.Sub(r.UpdatedAt) >= sweepFailAfter {
			if err := s.repo.SetSyncStatus(workCtx, r.User, r.ID, SyncFailed, ""); err != nil {
				if errors.Is(err, ErrBindingChanged) || errors.Is(err, ErrNotFound) {
					continue
				}
				return res, fmt.Errorf("fail stuck sync: %w", err)
			}
			res.SyncsFailed++
			continue
		}
		if err := s.syncs.RequeueSync(workCtx, r.User, r.ID); err != nil {
			if errors.Is(err, ErrBindingChanged) || errors.Is(err, ErrNotFound) {
				continue
			}
			return res, fmt.Errorf("requeue stuck sync: %w", err)
		}
		res.SyncsRequeued++
	}
	return res, nil
}
