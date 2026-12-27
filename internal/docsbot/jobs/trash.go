package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/riverqueue/river"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// StorageTrashArgs records the requested cloud cleanup. The document row is
// already gone, so the job preserves the expected document, its locator and the
// generation that held the copy (absent for jobs queued before accounts
// were known).
type StorageTrashArgs struct {
	UserID        string
	RemoteID      string
	Provider      string
	DocumentID    string `json:",omitempty"`
	OwnedDeletion bool   `json:",omitempty"`
	Generation    *int64 `json:",omitempty"`
}

// Kind implements river.JobArgs.
func (StorageTrashArgs) Kind() string { return "storage_trash" }

// Trasher is the subset of docsbot.Service the trash worker needs.
type Trasher interface {
	cloudLocker
	TrashRemote(ctx context.Context, user docsbot.UserID, provider docsbot.Provider, file docsbot.RemoteRef) error
}

// TrashNotifier tells the user the cloud file was left behind. Implemented by
// the telegram adapter; errors are returned, not logged: the worker logs them.
type TrashNotifier interface {
	RemoteKept(ctx context.Context, user docsbot.UserID, provider docsbot.Provider) error
}

type trashWorker struct {
	river.WorkerDefaults[StorageTrashArgs]
	svc    Trasher
	notify TrashNotifier
	gate   *OwnerGate
	log    *slog.Logger
}

// Work trashes one remote file. A revoked or disconnected grant, or running out
// of attempts, leaves the file in the cloud and tells the user to remove it. Only
// Google Drive gets more than one attempt.
func (w *trashWorker) Work(ctx context.Context, job *river.Job[StorageTrashArgs]) error {
	user, provider := docsbot.UserID(job.Args.UserID), docsbot.Provider(job.Args.Provider)

	id := docsbot.DocumentID(job.Args.DocumentID)
	if id == "" || !job.Args.OwnedDeletion || job.Args.Generation == nil {
		// A legacy payload cannot share the document lock with the old operation.
		w.log.DebugContext(ctx, "legacy trash skipped", "job_id", job.ID)
		notifyWarn(ctx, w.log, "RemoteKept", w.notify.RemoteKept(ctx, user, provider), user)
		return nil
	}
	file := docsbot.RemoteRef{
		DocID: docsbot.DocumentID(job.Args.DocumentID), RemoteID: job.Args.RemoteID,
	}
	target := &docsbot.CloudTarget{Provider: provider}
	if job.Args.Generation != nil {
		target.Generation = *job.Args.Generation
	} else {
		target = nil
	}
	ctx, release, lockErr := acquireCloudWork(ctx, w.svc, w.gate, w.log, user, id)
	if lockErr != nil {
		return lockErr
	}
	defer release()
	logStarted(ctx, w.log, "trash started", job.JobRow, "user_id", user, "doc_id", id, "provider", job.Args.Provider)
	if job.Attempt > 1 && provider == docsbot.ProviderYandex {
		// River may have rescued a worker that dispatched trash before dying.
		// The deleted document has no durable row to fence a second mutation, and
		// a path, unlike a Google Drive id, may be another file by now.
		notifyWarn(ctx, w.log, "RemoteKept", w.notify.RemoteKept(ctx, user, provider), user)
		w.log.InfoContext(ctx, "remote trash requires manual recovery", "job_id", job.ID, "user_id", user, "provider", job.Args.Provider)
		return nil
	}
	err := w.svc.TrashRemote(docsbot.WithQueuedCloud(ctx, target), user, provider, file)
	switch {
	case err == nil:
		w.log.InfoContext(ctx, "remote trash completed", "user_id", user, "provider", job.Args.Provider)
		return nil
	case errors.Is(err, docsbot.ErrStorageManual), provider == docsbot.ProviderYandex && errors.Is(err, docsbot.ErrStorageFull):
		notifyWarn(ctx, w.log, "RemoteKept", w.notify.RemoteKept(ctx, user, provider), user)
		w.log.InfoContext(ctx, "remote trash requires manual recovery", "job_id", job.ID, "user_id", user, "provider", job.Args.Provider)
		return nil
	case errors.Is(err, docsbot.ErrStorageRevoked), errors.Is(err, docsbot.ErrStorageDisconnected):
		notifyWarn(ctx, w.log, "RemoteKept", w.notify.RemoteKept(ctx, user, provider), user)
		w.log.WarnContext(ctx, "remote trash skipped: no storage access", "job_id", job.ID, "user_id", user, "provider", job.Args.Provider)
		return nil
	case job.Attempt >= job.MaxAttempts:
		notifyWarn(ctx, w.log, "RemoteKept", w.notify.RemoteKept(ctx, user, provider), user)
		w.log.ErrorContext(ctx, "remote trash failed permanently", "job_id", job.ID, "attempt", job.Attempt,
			"err", err, "user_id", user, "provider", job.Args.Provider)
		return fmt.Errorf("trash remote: %w", err)
	}
	w.log.DebugContext(ctx, "trash retry", "attempt", job.Attempt, "err", err, "user_id", user)
	return fmt.Errorf("trash remote: %w", err)
}

// RegisterStorageTrash registers the trash worker; gate as in RegisterUploadDocument.
func RegisterStorageTrash(workers *river.Workers, log *slog.Logger, svc Trasher, notify TrashNotifier, gate *OwnerGate) {
	river.AddWorker(workers, &trashWorker{svc: svc, notify: notify, gate: gate, log: log})
}
