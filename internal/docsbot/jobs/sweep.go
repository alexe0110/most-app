package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/riverqueue/river"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// sweepInterval is how often the sweeper looks for stuck uploads.
const sweepInterval = 10 * time.Minute

// SweepUploadsArgs is the periodic job that recovers uploads stuck in
// pending/uploading. It carries no payload.
type SweepUploadsArgs struct{}

// Kind implements river.JobArgs.
func (SweepUploadsArgs) Kind() string { return "sweep_uploads" }

// Sweeper is the subset of docsbot.Service the sweep worker needs.
type Sweeper interface {
	SweepStuckUploads(ctx context.Context) (docsbot.SweepResult, error)
}

type waitingJobReader interface {
	OldestWaitingJobAge(ctx context.Context, queue string) (time.Duration, error)
}

type sweepWorker struct {
	river.WorkerDefaults[SweepUploadsArgs]
	svc     Sweeper
	notify  Notifier
	waiting waitingJobReader
	log     *slog.Logger
}

// Work runs one sweep and tells the users whose uploads were failed.
func (w *sweepWorker) Work(ctx context.Context, _ *river.Job[SweepUploadsArgs]) error {
	res, err := w.svc.SweepStuckUploads(ctx)
	if err != nil {
		w.log.ErrorContext(ctx, "sweep uploads failed", "err", err,
			"found", res.Found, "requeued", res.Requeued, "failed", len(res.Failed))
		return fmt.Errorf("sweep uploads: %w", err)
	}
	for _, f := range res.Failed {
		noticeCtx := ctx
		if f.Binding != nil {
			noticeCtx = docsbot.WithBinding(ctx, *f.Binding)
		}
		notifyWarn(noticeCtx, w.log, "UploadOutcome", w.notify.UploadOutcome(noticeCtx, f.User, f.ID), f.User, f.ID)
	}
	attrs := []any{
		"found", res.Found, "requeued", res.Requeued, "failed", len(res.Failed),
		"syncs_requeued", res.SyncsRequeued, "syncs_failed", res.SyncsFailed, "busy", res.Busy,
	}
	if w.waiting != nil {
		age, err := w.waiting.OldestWaitingJobAge(ctx, UploadQueue)
		if err != nil {
			w.log.WarnContext(ctx, "measure cloud queue age failed", "err", err)
		} else {
			attrs = append(attrs, "oldest_waiting_job_age_seconds", age.Seconds())
		}
	}
	w.log.InfoContext(ctx, "sweep uploads finished", attrs...)
	return nil
}

// RegisterSweepUploads registers the sweep worker and returns its periodic job.
func RegisterSweepUploads(workers *river.Workers, log *slog.Logger, svc Sweeper, notify Notifier, waiting waitingJobReader) *river.PeriodicJob {
	river.AddWorker(workers, &sweepWorker{svc: svc, notify: notify, log: log, waiting: waiting})
	return river.NewPeriodicJob(
		river.PeriodicInterval(sweepInterval),
		func() (river.JobArgs, *river.InsertOpts) { return SweepUploadsArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true},
	)
}
