package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// ReminderQueue holds the expiry reminders, apart from the cloud queue: a
// reminder never waits behind uploads. A binary without a consumer of this
// queue leaves its jobs waiting, so the queue rolls out before anything
// schedules into it.
const ReminderQueue = "reminders"

// reminderWorkers is how many reminders a process sends at once; one keeps
// the Telegram rate per process low, and reminders are rare.
const reminderWorkers = 1

// reminderAttempts lets a reminder outlive hours without Telegram: River waits
// attempt^4 seconds (±10%) after each failure, which adds up to 39 974 s, about
// 11 hours, before the 12th attempt. Reminders are due in the morning, so the last
// attempt is on the evening of the same day; a 13th would come at night. A job
// keeps the limit it was inserted with.
const reminderAttempts = 12

// ExpiryReminderArgs is the River job that sends one expiry reminder. Version
// is the reminder version it was scheduled for: an edit or a deletion makes
// it stale, and it does nothing then.
type ExpiryReminderArgs struct {
	UserID     string
	DocumentID string
	Version    int64
}

// Kind implements river.JobArgs.
func (ExpiryReminderArgs) Kind() string { return "expiry_reminder" }

// ReminderQueueConfig is the reminders queue for jobs.New.
func ReminderQueueConfig() river.QueueConfig { return river.QueueConfig{MaxWorkers: reminderWorkers} }

// InsertReminder schedules the reminder's job at r.RemindAt in tx. The job is
// unique by its arguments, so inserting the same version again is a no-op.
func (q *Queue) InsertReminder(ctx context.Context, tx pgx.Tx, user docsbot.UserID, r docsbot.Reminder) error {
	args := ExpiryReminderArgs{UserID: string(user), DocumentID: string(r.DocID), Version: r.Version}
	if _, err := q.client.InsertTx(ctx, tx, args, reminderInsertOpts(r.RemindAt)); err != nil {
		return fmt.Errorf("insert reminder job: %w", err)
	}
	return nil
}

func reminderInsertOpts(at time.Time) *river.InsertOpts {
	return &river.InsertOpts{
		Queue: ReminderQueue, ScheduledAt: at, MaxAttempts: reminderAttempts, UniqueOpts: river.UniqueOpts{ByArgs: true},
	}
}

// ReminderSender is the subset of docsbot.Service the reminder worker needs.
type ReminderSender interface {
	DueReminder(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, version int64) (docsbot.ReminderDue, error)
	MarkReminderSent(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, version int64) error
}

// ReminderNotifier sends the user the reminder. Implemented by the telegram
// adapter: a chat Telegram refuses is docsbot.ErrChatUnreachable.
type ReminderNotifier interface {
	ExpiryReminder(ctx context.Context, user docsbot.UserID, doc docsbot.DocumentID) error
}

type reminderWorker struct {
	river.WorkerDefaults[ExpiryReminderArgs]
	svc    ReminderSender
	notify ReminderNotifier
	log    *slog.Logger
}

// Work sends one reminder, at least once: the reminder is closed only after
// Telegram took the message or retries are exhausted. A crash or a Telegram
// timeout after delivery can make River run the job again and the user
// may get it twice; that is preferred to losing it. A transient failure is
// retried up to the job's attempts (reminderAttempts); a refused chat is closed
// without retries.
func (w *reminderWorker) Work(ctx context.Context, job *river.Job[ExpiryReminderArgs]) error {
	user, id, version := docsbot.UserID(job.Args.UserID), docsbot.DocumentID(job.Args.DocumentID), job.Args.Version
	attrs := []any{"job_id", job.ID, "attempt", job.Attempt, "user_id", user, "doc_id", id}
	due, err := w.svc.DueReminder(ctx, user, id, version)
	if err != nil {
		return fmt.Errorf("load reminder: %w", err)
	}
	if due != docsbot.ReminderSend {
		w.log.InfoContext(ctx, "expiry reminder skipped", append(attrs, "outcome", due)...)
		return nil
	}
	sendErr := w.notify.ExpiryReminder(ctx, user, id)
	switch {
	case sendErr == nil:
	case errors.Is(sendErr, docsbot.ErrChatUnreachable):
		w.log.InfoContext(ctx, "expiry reminder undeliverable: chat refused", attrs...)
	case job.Attempt >= job.MaxAttempts:
		w.log.ErrorContext(ctx, "expiry reminder failed permanently", append(attrs, "err", sendErr)...)
	default:
		w.log.WarnContext(ctx, "expiry reminder retry", append(attrs, "err", sendErr)...)
		return fmt.Errorf("send reminder: %w", sendErr)
	}
	// A send timeout or shutdown must not cancel the final version-guarded
	// write: on the last attempt there is no subsequent job to close it.
	closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := w.svc.MarkReminderSent(closeCtx, user, id, version); err != nil {
		return fmt.Errorf("close reminder: %w", err)
	}
	if sendErr != nil && !errors.Is(sendErr, docsbot.ErrChatUnreachable) {
		return fmt.Errorf("send reminder: %w", sendErr)
	}
	if sendErr == nil {
		w.log.InfoContext(ctx, "expiry reminder sent", append(attrs, "late_ms", time.Since(job.ScheduledAt).Milliseconds())...)
	}
	return nil
}

// RegisterExpiryReminder registers the reminder worker; its jobs go to
// ReminderQueue, which jobs.New must be given (ReminderQueueConfig).
func RegisterExpiryReminder(workers *river.Workers, log *slog.Logger, svc ReminderSender, notify ReminderNotifier) {
	river.AddWorker(workers, &reminderWorker{svc: svc, notify: notify, log: log})
}
