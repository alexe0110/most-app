package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/riverqueue/river"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// StorageTrashArgs is the River job that moves a deleted document's cloud file
// to the provider's trash. The document row is already gone, so the job carries
// the remote id.
type StorageTrashArgs struct {
	UserID   string
	RemoteID string
	Provider string
}

// Kind implements river.JobArgs.
func (StorageTrashArgs) Kind() string { return "storage_trash" }

// Trasher is the subset of docsbot.Service the trash worker needs.
type Trasher interface {
	TrashRemote(ctx context.Context, user docsbot.UserID, provider docsbot.Provider, remoteID string) error
}

// TrashNotifier tells the user the cloud file was left behind. Implemented by
// the telegram adapter; errors are returned, not logged: the worker logs them.
type TrashNotifier interface {
	RemoteKept(ctx context.Context, user docsbot.UserID) error
}

type trashWorker struct {
	river.WorkerDefaults[StorageTrashArgs]
	svc    Trasher
	notify TrashNotifier
	log    *slog.Logger
}

// Work trashes one remote file. A revoked or disconnected grant, or running out
// of attempts, leaves the file in the cloud and tells the user to remove it.
func (w *trashWorker) Work(ctx context.Context, job *river.Job[StorageTrashArgs]) error {
	user := docsbot.UserID(job.Args.UserID)

	err := w.svc.TrashRemote(ctx, user, docsbot.Provider(job.Args.Provider), job.Args.RemoteID)
	switch {
	case err == nil:
		w.log.InfoContext(ctx, "remote file trashed", "user_id", user, "provider", job.Args.Provider)
		return nil
	case errors.Is(err, docsbot.ErrStorageRevoked), errors.Is(err, docsbot.ErrStorageDisconnected):
		notifyWarn(ctx, w.log, "RemoteKept", w.notify.RemoteKept(ctx, user), user)
		w.log.WarnContext(ctx, "remote trash skipped: no storage access", "job_id", job.ID, "user_id", user, "provider", job.Args.Provider)
		return nil
	case job.Attempt >= job.MaxAttempts:
		notifyWarn(ctx, w.log, "RemoteKept", w.notify.RemoteKept(ctx, user), user)
		w.log.ErrorContext(ctx, "remote trash failed permanently", "job_id", job.ID, "attempt", job.Attempt,
			"err", err, "user_id", user, "provider", job.Args.Provider)
		return fmt.Errorf("trash remote: %w", err)
	}
	w.log.DebugContext(ctx, "trash retry", "attempt", job.Attempt, "err", err, "user_id", user)
	return fmt.Errorf("trash remote: %w", err)
}

// RegisterStorageTrash registers the trash worker.
func RegisterStorageTrash(workers *river.Workers, log *slog.Logger, svc Trasher, notify TrashNotifier) {
	river.AddWorker(workers, &trashWorker{svc: svc, notify: notify, log: log})
}
