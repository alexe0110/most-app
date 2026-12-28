package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/riverqueue/river"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/admission"
)

// UploadQueue contains all cloud mutations. Job ownership is coordinated
// across processes; production keeps one worker during the rollout.
const UploadQueue = "drive_upload"

// UploadDocumentArgs is the River job that backs a saved document up to the cloud.
type UploadDocumentArgs struct {
	UserID     string
	DocumentID string
	Target     *docsbot.CloudTarget `json:",omitempty"`
}

// Kind implements river.JobArgs.
func (UploadDocumentArgs) Kind() string { return "upload_document" }

// Backuper is the subset of docsbot.Service the worker needs.
type Backuper interface {
	cloudLocker
	Backup(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID) (docsbot.BackupResult, error)
	MarkBackupFailed(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, reason docsbot.BackupReason) error
}

// Notifier tells the user in Telegram how an upload ended. Implemented by the
// telegram adapter, which only returns errors; the worker logs them (see
// notifyWarn) and never fails the job over a notice.
type Notifier interface {
	// UploadOutcome reports a document's final state (backed up, failed or too large).
	UploadOutcome(ctx context.Context, user docsbot.UserID, doc docsbot.DocumentID) error
	Reconnect(ctx context.Context, user docsbot.UserID) error
}

// notifyWarn logs a failed user notification at Warn. A notice is best-effort:
// failing the job would retry the upload and could repeat the notice. The log
// carries ids only, never titles or file ids.
func notifyWarn(ctx context.Context, log *slog.Logger, notice string, err error, user docsbot.UserID, doc ...docsbot.DocumentID) {
	if err == nil {
		return
	}
	attrs := []any{"notice", notice, "err", err, "user_id", user}
	if len(doc) > 0 {
		attrs = append(attrs, "doc_id", doc[0])
	}
	log.WarnContext(ctx, "notify user failed", attrs...)
}

type uploadWorker struct {
	river.WorkerDefaults[UploadDocumentArgs]
	svc    Backuper
	notify Notifier
	gate   *OwnerGate
	log    *slog.Logger
}

// Work uploads one document. A revoked grant is terminal until the user
// reconnects, full cloud storage until the user frees space; other errors are retried by River until MaxAttempts.
func (w *uploadWorker) Work(ctx context.Context, job *river.Job[UploadDocumentArgs]) error {
	user := docsbot.UserID(job.Args.UserID)
	id := docsbot.DocumentID(job.Args.DocumentID)

	ctx, release, lockErr := acquireCloudWork(ctx, w.svc, w.gate, w.log, user, id)
	if lockErr != nil {
		return lockErr
	}
	defer release()
	start := time.Now()
	logStarted(ctx, w.log, "upload started", job.JobRow, "user_id", user, "doc_id", id)

	res, err := w.svc.Backup(docsbot.WithQueuedCloud(ctx, job.Args.Target), user, id)
	if res.Binding != nil {
		ctx = docsbot.WithBinding(ctx, *res.Binding)
	}
	switch {
	case errors.Is(err, docsbot.ErrBindingChanged):
		w.log.DebugContext(ctx, "stale cloud operation skipped", "job_id", job.ID)
		return nil
	case admission.Rejected(err), errors.Is(err, docsbot.ErrCloudBusy), errors.Is(err, docsbot.ErrUploadChanged):
		return river.JobSnooze(5 * time.Second)
	case errors.Is(err, docsbot.ErrUploadSettling):
		w.log.DebugContext(ctx, "earlier upload may still land", "job_id", job.ID, "attempt", job.Attempt, "err", err, "user_id", user, "doc_id", id)
		return river.JobSnooze(docsbot.UploadSettleTime)
	case errors.Is(err, docsbot.ErrStorageManual), errors.Is(err, docsbot.ErrIndependentCopy):
		reason := docsbot.BackupReasonManual
		if res.Binding != nil && res.Binding.Provider == docsbot.ProviderGoogle {
			reason = docsbot.BackupReasonUncertain
		}
		if errors.Is(err, docsbot.ErrIndependentCopy) {
			reason = docsbot.BackupReasonIndependent
		}
		// The remote write may have landed even if shutdown canceled the job.
		resultCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := w.svc.MarkBackupFailed(resultCtx, user, id, reason); err != nil {
			return fmt.Errorf("record cloud copy outcome: %w", err)
		}
		notifyWarn(resultCtx, w.log, "UploadOutcome", w.notify.UploadOutcome(resultCtx, user, id), user, id)
		return nil
	case errors.Is(err, docsbot.ErrAccountUnknown):
		if err := w.svc.MarkBackupFailed(ctx, user, id, giveUpReason(res, docsbot.BackupReasonUnavailable)); err != nil {
			return err
		}
		notifyWarn(ctx, w.log, "UploadOutcome", w.notify.UploadOutcome(ctx, user, id), user, id)
		return nil
	case errors.Is(err, docsbot.ErrStorageRevoked):
		if err := w.svc.MarkBackupFailed(ctx, user, id, giveUpReason(res, docsbot.BackupReasonRevoked)); err != nil {
			w.log.ErrorContext(ctx, "mark backup failed", "err", err, "user_id", user, "doc_id", id)
			if errors.Is(err, docsbot.ErrBindingChanged) {
				return nil
			}
		}
		notifyWarn(ctx, w.log, "UploadOutcome", w.notify.UploadOutcome(ctx, user, id), user, id)
		notifyWarn(ctx, w.log, "Reconnect", w.notify.Reconnect(ctx, user), user)
		w.log.WarnContext(ctx, "storage upload: access revoked", "job_id", job.ID, "attempt", job.Attempt,
			"user_id", user, "doc_id", id, "duration_ms", time.Since(start).Milliseconds())
		return nil
	case errors.Is(err, docsbot.ErrStorageFull):
		// Terminal at once, like a revoked grant, but there is nothing to reconnect.
		if err := w.svc.MarkBackupFailed(ctx, user, id, giveUpReason(res, docsbot.BackupReasonQuota)); err != nil {
			w.log.ErrorContext(ctx, "mark backup failed", "err", err, "user_id", user, "doc_id", id)
			if errors.Is(err, docsbot.ErrBindingChanged) {
				return nil
			}
		}
		notifyWarn(ctx, w.log, "UploadOutcome", w.notify.UploadOutcome(ctx, user, id), user, id)
		w.log.WarnContext(ctx, "storage upload: no space left", "job_id", job.ID, "attempt", job.Attempt,
			"user_id", user, "doc_id", id, "duration_ms", time.Since(start).Milliseconds())
		return nil
	case err != nil:
		if job.Attempt >= job.MaxAttempts && res.Binding != nil {
			if markErr := w.svc.MarkBackupFailed(ctx, user, id, giveUpReason(res, docsbot.BackupReasonUnavailable)); markErr != nil {
				w.log.ErrorContext(ctx, "mark backup failed", "err", markErr, "user_id", user, "doc_id", id)
				if errors.Is(markErr, docsbot.ErrBindingChanged) {
					return nil
				}
			}
			notifyWarn(ctx, w.log, "UploadOutcome", w.notify.UploadOutcome(ctx, user, id), user, id)
			w.log.ErrorContext(ctx, "storage upload failed permanently", "job_id", job.ID, "attempt", job.Attempt,
				"err", err, "user_id", user, "doc_id", id, "duration_ms", time.Since(start).Milliseconds())
		} else {
			w.log.DebugContext(ctx, "upload retry", "attempt", job.Attempt, "err", err, "user_id", user, "doc_id", id)
		}
		return fmt.Errorf("upload document: %w", err)
	}
	if res.OrphanTrashErr != nil {
		w.log.ErrorContext(ctx, "trash orphan remote file failed", "err", res.OrphanTrashErr, "job_id", job.ID, "user_id", user, "doc_id", id)
	}
	if res.Noop {
		w.log.DebugContext(ctx, "upload noop", "job_id", job.ID, "attempt", job.Attempt, "user_id", user, "doc_id", id)
		return nil
	}
	w.log.InfoContext(ctx, "upload finished", "user_id", user, "doc_id", id, "category", res.Doc.Category,
		"backup_status", res.Doc.BackupStatus, "duration_ms", time.Since(start).Milliseconds())
	// A too-large file stays in Telegram (backup_status=too_large); the outcome
	// still updates its status line.
	notifyWarn(ctx, w.log, "UploadOutcome", w.notify.UploadOutcome(ctx, user, id), user, id)
	return nil
}

// giveUpReason is what to record for an upload that ends with res for cause.
func giveUpReason(res docsbot.BackupResult, cause docsbot.BackupReason) docsbot.BackupReason {
	var provider docsbot.Provider
	if res.Binding != nil {
		provider = res.Binding.Provider
	}
	return docsbot.GiveUpReason(res.Doc, provider, cause)
}

// RegisterUploadDocument registers the upload worker; gate caps the owner's
// parallel cloud jobs (nil: no cap).
func RegisterUploadDocument(workers *river.Workers, log *slog.Logger, svc Backuper, notify Notifier, gate *OwnerGate) {
	river.AddWorker(workers, &uploadWorker{svc: svc, notify: notify, gate: gate, log: log})
}
