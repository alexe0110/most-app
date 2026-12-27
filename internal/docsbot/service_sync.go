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
// category folder and name. The worker can retry before a write starts, and after
// a lost result where the write may be repeated (Document.PlaceRepeatable);
// elsewhere a lost result requires manual recovery before another cloud mutation.
// A document outside the user's chosen cloud, or in another account of it, is
// never touched: its sync fails as with a disconnected cloud.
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
	if doc.BackupStatus != BackupBackedUp || doc.RemoteID == "" || doc.SyncStatus != SyncPending {
		return SyncResult{Doc: doc, Noop: true}, nil
	}

	b, storage, err := s.binding(ctx, user)
	if err != nil {
		return SyncResult{}, err
	}
	defer func() {
		result.Binding = &b
		if result.Doc.ID == "" {
			result.Doc = doc
		}
	}()
	ctx = WithBinding(ctx, b)
	if doc.SyncReason == SyncReasonInFlight && !doc.PlaceRepeatable() {
		// The previous worker lost its session before recording the outcome.
		return s.finishRemoteSync(ctx, user, doc, RemoteSyncOutcome{RemoteID: doc.RemoteID, Status: SyncFailed, Reason: SyncReasonUncertain})
	}
	if b.Provider == "" || doc.BackupProvider != b.Provider || b.Copy(doc) == CopyOtherAccount {
		return s.syncFailed(ctx, user, b, doc, ErrStorageDisconnected)
	}
	if b.Provider == ProviderYandex && b.Copy(doc) != CopyOwn {
		if !b.Active {
			return s.syncFailed(ctx, user, b, doc, ErrStorageRevoked)
		}
		return s.syncFailed(ctx, user, b, doc, ErrStorageManual)
	}
	proofNeeded := needsProof(b, doc)
	if proofNeeded {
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
	// Proof may have filled the copy account and a previously unknown account.
	// The claim compares the row actually read after proof.
	if proofNeeded {
		current, err := s.repo.DocumentByID(ctx, user, id)
		if err != nil || current.MetaVersion != doc.MetaVersion || current.RemoteID != doc.RemoteID {
			return SyncResult{Noop: err == nil}, err
		}
		doc = current
	}
	ctx = WithBinding(ctx, b)
	return s.claimAndPushSync(ctx, user, storage, b, doc)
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
		won, serr := s.transitionSync(ctx, user, b, doc, SyncFailed, "")
		if serr != nil || !won {
			return SyncResult{Noop: serr == nil}, serr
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
		Generation: b.Generation, FromReason: doc.SyncReason,
	}
	won, err := s.repo.TransitionSyncStatus(ctx, user, doc.ID, change)
	if err != nil {
		return false, fmt.Errorf("transition sync status to %s: %w", to, err)
	}
	return won, nil
}

// claimAndPushSync persists a marker before performing any remote mutation. A
// remote error with an unknown outcome leads to another attempt only where the
// mutation may be repeated.
func (s *Service) claimAndPushSync(ctx context.Context, user UserID, storage Storage, b Binding, doc Document) (SyncResult, error) {
	var data []byte
	var mime string
	if doc.ContentDirty {
		admitted, release, err := s.media.Acquire(ctx, string(user), admission.Single)
		if err != nil {
			return SyncResult{Doc: doc}, err
		}
		defer release()
		ctx = admitted
		data, mime, err = s.files.Download(ctx, doc.TgFileID)
		if err != nil {
			return SyncResult{Doc: doc}, fmt.Errorf("download file: %w", err)
		}
	}
	won, err := s.syncs.ClaimRemoteSync(ctx, user, doc)
	if err != nil || !won {
		return SyncResult{Noop: err == nil}, err
	}
	remoteID, err := s.pushToRemote(ctx, storage, doc, Replacement{MIME: mime, Data: data}, b.Account)
	outcome := RemoteSyncOutcome{RemoteID: remoteID, Status: SyncOK}
	if err != nil {
		outcome = failedSyncOutcome(doc, err)
	}
	result, finishErr := s.finishRemoteSync(ctx, user, doc, outcome)
	if finishErr != nil || result.Noop {
		return result, finishErr
	}
	if outcome.Status == SyncPending {
		// The document as this attempt saw it: giving up on it must not fail an
		// edit made meanwhile.
		doc.SyncReason = ""
		return SyncResult{Doc: doc}, err
	}
	if errors.Is(err, ErrStorageDisconnected) {
		result.Noop = true
	}
	return result, nil
}

// failedSyncOutcome is what err leaves of the document's sync. Pending means
// another attempt follows.
func failedSyncOutcome(doc Document, err error) RemoteSyncOutcome {
	outcome := RemoteSyncOutcome{RemoteID: doc.RemoteID, Status: SyncFailed}
	switch {
	case errors.Is(err, ErrRemoteMissing):
		outcome.Status = SyncMissing
	case errors.Is(err, ErrStorageManual), errors.Is(err, ErrAccountUnknown):
		outcome.Reason = SyncReasonManual
	case errors.Is(err, ErrStorageRevoked):
		outcome.Reason = SyncReasonRevoked
	case errors.Is(err, ErrStorageDisconnected):
	case errors.Is(err, ErrCloudBusy), doc.PlaceRepeatable():
		outcome.Status = SyncPending
	default:
		outcome.Reason = SyncReasonUncertain
	}
	return outcome
}

func (s *Service) finishRemoteSync(ctx context.Context, user UserID, doc Document, outcome RemoteSyncOutcome) (SyncResult, error) {
	current, err := s.syncs.CompleteRemoteSync(ctx, user, doc, outcome)
	if errors.Is(err, ErrNotFound) {
		return SyncResult{Noop: true}, nil
	}
	if err != nil {
		return SyncResult{}, fmt.Errorf("finish remote sync: %w", err)
	}
	return SyncResult{Doc: current, Missing: current.SyncStatus == SyncMissing,
		Manual: current.SyncReason == SyncReasonManual || current.SyncReason == SyncReasonUncertain}, nil
}

// pushToRemote applies the document's content, folder and name to the remote
// file and returns the file's current remote id.
func (s *Service) pushToRemote(ctx context.Context, storage Storage, doc Document, r Replacement, account AccountKey) (string, error) {
	user := doc.UserID
	to := remotePlacement(doc)
	to.Account = account
	var replaced ReplacementResult
	if doc.ContentDirty {
		r.DocID, r.RemoteID, r.Category, r.Name = to.DocID, to.RemoteID, to.Category, to.Name
		var err error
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
	snapshot, ok := ctx.Value(syncSnapshotKey{}).(Document)
	b, bound := ExpectedBinding(ctx)
	if !ok {
		var err error
		snapshot, err = s.repo.DocumentByID(ctx, user, id)
		if err != nil {
			return err
		}
	}
	if !bound {
		var err error
		b, _, err = s.binding(ctx, user)
		if err != nil {
			return err
		}
		ctx = WithBinding(ctx, b)
	}
	won, err := s.transitionSync(ctx, user, b, snapshot, SyncFailed, reason)
	if err == nil && !won {
		return ErrBindingChanged
	}
	return err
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

// sweepStuckSyncs recovers syncs left pending (a worker died, or failing the
// sync failed on the last attempt): requeue them, and fail the ones stuck for too
// long. Requeueing leaves updated_at alone, so the clock keeps running.
func (s *Service) sweepStuckSyncs(ctx context.Context, now time.Time, res SweepResult) (SweepResult, error) {
	rows, err := s.repo.StuckSyncs(ctx, now.Add(-sweepStaleAfter), sweepBatch)
	if err != nil {
		return res, fmt.Errorf("list stuck syncs: %w", err)
	}
	for _, r := range rows {
		if err := s.sweepSync(ctx, now, r, &res); err != nil {
			return res, err
		}
	}
	return res, nil
}

func (s *Service) sweepSync(ctx context.Context, now time.Time, r StuckUpload, res *SweepResult) error {
	ctx, release, err := s.LockCloudWork(ctx, r.User, r.ID)
	if errors.Is(err, ErrCloudBusy) {
		res.Busy++
		return nil
	}
	if err != nil {
		return err
	}
	defer release()
	if r.Binding != nil {
		ctx = WithBinding(ctx, *r.Binding)
	}
	doc, err := s.repo.DocumentByID(ctx, r.User, r.ID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if doc.SyncStatus != SyncPending || doc.BackupStatus != BackupBackedUp || doc.UpdatedAt.After(r.UpdatedAt) {
		return nil
	}
	// A change its worker never finished is queued again where that is safe.
	unknown := doc.SyncReason == SyncReasonInFlight && !doc.PlaceRepeatable()
	if unknown || now.Sub(r.UpdatedAt) >= sweepFailAfter {
		reason := ""
		if unknown {
			reason = SyncReasonUncertain
		}
		b := Binding{}
		if r.Binding != nil {
			b = *r.Binding
		}
		won, err := s.transitionSync(ctx, r.User, b, doc, SyncFailed, reason)
		if errors.Is(err, ErrBindingChanged) || errors.Is(err, ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if won {
			res.SyncsFailed++
		}
		return nil
	}
	if err := s.syncs.RequeueSync(ctx, r.User, r.ID); err != nil {
		if errors.Is(err, ErrBindingChanged) || errors.Is(err, ErrNotFound) {
			return nil
		}
		return err
	}
	res.SyncsRequeued++
	return nil
}

type syncSnapshotKey struct{}

// WithSyncSnapshot fences a terminal worker failure against a newer edit.
func WithSyncSnapshot(ctx context.Context, doc Document) context.Context {
	if doc.ID == "" {
		return ctx
	}
	return context.WithValue(ctx, syncSnapshotKey{}, doc)
}
