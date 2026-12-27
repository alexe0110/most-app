//go:build integration

package jobs_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/jobs"
	"github.com/alexe0110/most-app/internal/docsbot/postgres"
	pjobs "github.com/alexe0110/most-app/internal/platform/jobs"
)

// reminderPlan is a reminder of doc due at, for an expiry the day after.
func reminderPlan(doc docsbot.DocumentID, at time.Time) docsbot.ReminderPlan {
	expires := docsbot.DateOf(at).AddDays(1)
	return docsbot.ReminderPlan{Doc: doc, ExpiresOn: expires, LeadDays: 1, RemindAt: at}
}

// reminderJob is the user's expiry_reminder job of a version.
type reminderJob struct {
	Queue, State string
	ScheduledAt  time.Time
	MaxAttempts  int
	Args         jobs.ExpiryReminderArgs
}

func (e txEnv) reminderJobs(t *testing.T) []reminderJob {
	t.Helper()
	rows, err := e.pool.Query(t.Context(),
		`select queue, state::text, scheduled_at, max_attempts, args from river_job where kind = $1 and args->>'UserID' = $2 order by id`,
		jobs.ExpiryReminderArgs{}.Kind(), string(e.user))
	require.NoError(t, err)
	defer rows.Close()
	var out []reminderJob
	for rows.Next() {
		var j reminderJob
		var raw []byte
		require.NoError(t, rows.Scan(&j.Queue, &j.State, &j.ScheduledAt, &j.MaxAttempts, &raw))
		require.NoError(t, json.Unmarshal(raw, &j.Args))
		out = append(out, j)
	}
	require.NoError(t, rows.Err())
	return out
}

// A reminder schedules one job per version in the reminders queue, at its
// instant; inserting the same version again changes nothing, and erasing the
// user's data cancels the jobs.
func TestReminderJob_scheduledUniqueAndCancelled(t *testing.T) {
	e := newTxEnv(t)
	ctx := t.Context()
	id := e.seed(t, "saved", "none", "ok")
	rem := postgres.NewReminders(e.pool, e.jq)
	at := time.Now().Add(48 * time.Hour).Truncate(time.Microsecond)

	first, err := rem.SetReminder(ctx, e.user, reminderPlan(id, at))
	require.NoError(t, err)
	got := e.reminderJobs(t)
	require.Len(t, got, 1)
	require.Equal(t, jobs.ReminderQueue, got[0].Queue)
	require.Equal(t, "scheduled", got[0].State)
	require.True(t, at.Equal(got[0].ScheduledAt), "scheduled at the reminder's instant")
	require.Equal(t, 12, got[0].MaxAttempts, "more than the client's default")
	require.Equal(t, jobs.ExpiryReminderArgs{UserID: string(e.user), DocumentID: string(id), Version: first.Version}, got[0].Args)

	tx, err := e.pool.Begin(ctx)
	require.NoError(t, err)
	require.NoError(t, e.jq.InsertReminder(ctx, tx, e.user, first))
	require.NoError(t, tx.Commit(ctx))
	require.Len(t, e.reminderJobs(t), 1, "the same version is one job")

	second, err := rem.SetReminder(ctx, e.user, reminderPlan(id, at.Add(time.Hour)))
	require.NoError(t, err)
	got = e.reminderJobs(t)
	require.Len(t, got, 2, "an edit schedules its own job; the old one finds a stale version")
	require.Equal(t, second.Version, got[1].Args.Version)

	broken := failAfterCancel{Queue: e.jq, err: errors.New("delete failed")}
	require.ErrorIs(t, e.docs(broken).DeleteUserData(ctx, e.user), broken.err)
	require.Equal(t, got, e.reminderJobs(t), "rollback keeps the scheduled jobs")
	r, err := rem.DueReminder(ctx, e.user, id, second.Version)
	require.NoError(t, err)
	require.Equal(t, second.Version, r.Version)

	require.NoError(t, e.docs(e.jq).DeleteUserData(ctx, e.user))
	require.Empty(t, e.reminderJobs(t))
}

type failAfterCancel struct {
	*jobs.Queue
	err error
}

func (f failAfterCancel) CancelUserJobsTx(ctx context.Context, tx pgx.Tx, user docsbot.UserID) error {
	if err := f.Queue.CancelUserJobsTx(ctx, tx, user); err != nil {
		return err
	}
	return f.err
}

// failReminderAfterInsert schedules the job for real, then fails.
type failReminderAfterInsert struct {
	*jobs.Queue
	err error
}

func (f failReminderAfterInsert) InsertReminder(ctx context.Context, tx pgx.Tx, user docsbot.UserID, r docsbot.Reminder) error {
	if err := f.Queue.InsertReminder(ctx, tx, user, r); err != nil {
		return err
	}
	return f.err
}

// The row and its job commit together: a failure after the job reached
// river_job rolls both back.
func TestReminderJob_failedTxLeavesNeither(t *testing.T) {
	e := newTxEnv(t)
	ctx := t.Context()
	id := e.seed(t, "saved", "none", "ok")
	boom := errors.New("queue down")
	rem := postgres.NewReminders(e.pool, failReminderAfterInsert{Queue: e.jq, err: boom})

	_, err := rem.SetReminder(ctx, e.user, reminderPlan(id, time.Now().Add(time.Hour)))

	require.ErrorIs(t, err, boom)
	require.Empty(t, e.reminderJobs(t))
	var rows int
	require.NoError(t, e.pool.QueryRow(ctx, `select count(*) from document_reminders`).Scan(&rows))
	require.Zero(t, rows)
}

// recordingReminders is the reminder notifier of a started queue.
type recordingReminders struct {
	mu   sync.Mutex
	sent []docsbot.DocumentID
}

func (r *recordingReminders) ExpiryReminder(_ context.Context, _ docsbot.UserID, doc docsbot.DocumentID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sent = append(r.sent, doc)
	return nil
}

func (r *recordingReminders) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.sent)
}

// A due reminder runs through River in its own queue: it is sent once and
// closed, and the stale job of the earlier version sends nothing.
func TestReminderJob_runsOnceInItsQueue(t *testing.T) {
	e := newTxEnv(t)
	ctx := t.Context()
	id := e.seed(t, "saved", "none", "ok")
	log := slog.New(slog.DiscardHandler)
	rem := postgres.NewReminders(e.pool, e.jq)
	svc := docsbot.NewService(docsbot.Ports{Repo: e.docs(e.jq), Reminders: rem})
	notify := &recordingReminders{}
	workers := river.NewWorkers()
	jobs.RegisterExpiryReminder(workers, log, svc, notify)
	queue, err := pjobs.New(e.pool, log, workers, map[string]river.QueueConfig{jobs.ReminderQueue: jobs.ReminderQueueConfig()})
	require.NoError(t, err)
	past := time.Now().Add(-time.Minute)
	_, err = rem.SetReminder(ctx, e.user, reminderPlan(id, past))
	require.NoError(t, err)
	last, err := rem.SetReminder(ctx, e.user, reminderPlan(id, past))
	require.NoError(t, err)

	startQueue(t, queue)
	awaitQueueDrained(t, e.pool)

	require.Equal(t, 1, notify.count(), "the stale version sent nothing")
	var sent bool
	require.NoError(t, e.pool.QueryRow(ctx, `select sent_at is not null from document_reminders where version = $1`, last.Version).Scan(&sent))
	require.True(t, sent)
}
