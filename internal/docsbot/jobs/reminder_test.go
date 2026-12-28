package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
)

// countingReminders is the reminder notifier: it counts the reminders sent
// and answers with err.
type countingReminders struct {
	err  error
	sent int
}

func (c *countingReminders) ExpiryReminder(context.Context, docsbot.UserID, docsbot.DocumentID) error {
	if c.err == nil {
		c.sent++
	}
	return c.err
}

// reminderWorkerEnv is the worker over a real Service in UTC+5, fakes behind
// it and a clock the test sets, with secretDoc's reminder set: expiry
// 31.01.2027, a week ahead (24.01.2027 10:00 in the zone).
type reminderWorkerEnv struct {
	svc     *docsbot.Service
	rem     *docsbottest.FakeReminders
	repo    *docsbottest.FakeRepo
	notify  *countingReminders
	now     time.Time
	version int64
}

func newReminderWorkerEnv(t *testing.T) *reminderWorkerEnv {
	t.Helper()
	zone := time.FixedZone("UTC+5", 5*60*60)
	repo := docsbottest.NewFakeRepo()
	repo.Seed(secretDoc)
	e := &reminderWorkerEnv{repo: repo, rem: docsbottest.NewFakeReminders(repo), notify: &countingReminders{}}
	e.now = time.Date(2026, 12, 22, 12, 0, 0, 0, zone)
	e.svc = docsbottest.NewCloudsService(repo, docsbottest.Google(docsbottest.FakeStorage{}), docsbottest.Ports{Reminders: e.rem},
		docsbot.WithClock(func() time.Time { return e.now }), docsbot.WithLocation(zone))
	card, err := e.svc.SetReminder(t.Context(), secretDoc.UserID, secretDoc.ID, docsbot.Date{Year: 2027, Month: time.January, Day: 31}, 7)
	require.NoError(t, err)
	e.version = card.Reminder.Version
	e.now = card.Reminder.RemindAt
	return e
}

func (e *reminderWorkerEnv) job(version int64, attempt int) *river.Job[ExpiryReminderArgs] {
	return &river.Job[ExpiryReminderArgs]{
		JobRow: &rivertype.JobRow{ID: 9, Attempt: attempt, MaxAttempts: reminderAttempts},
		Args:   ExpiryReminderArgs{UserID: string(secretDoc.UserID), DocumentID: string(secretDoc.ID), Version: version},
	}
}

// A reminder survives an outage of Telegram of some ten hours and is not sent in
// the night after: that is how long River's own policy spreads its attempts.
func TestReminder_retriesSpanHalfADay(t *testing.T) {
	opts := reminderInsertOpts(time.Now())
	job := &rivertype.JobRow{}
	var span time.Duration
	for job.Attempt = 1; job.Attempt < opts.MaxAttempts; job.Attempt++ {
		require.Zero(t, (&reminderWorker{}).NextRetry(&river.Job[ExpiryReminderArgs]{JobRow: job}), "the worker leaves it to the client's policy")
		span += time.Until((&river.DefaultClientRetryPolicy{}).NextRetry(job))
		job.Errors = append(job.Errors, rivertype.AttemptError{Attempt: job.Attempt}) // River asks before it records the failure
	}
	require.InDelta(t, 11.1, span.Hours(), 1.2, "about 11 hours, ±10%% of jitter")
}

// The reminder goes out once and is then closed; anything that makes it stale
// sends nothing. A refused chat closes it without retries; another failure
// keeps it open for River's next attempt.
func TestReminderWorker_work(t *testing.T) {
	boom := errors.New("telegram 502")
	tests := []struct {
		name       string
		prepare    func(t *testing.T, e *reminderWorkerEnv) int64 // returns the job's version
		notifyErr  error
		attempt    int
		wantErr    error
		wantSent   int
		wantClosed bool
		wantLog    string
	}{
		{"fires", nil, nil, 1, nil, 1, true, "expiry reminder sent"},
		{"a stale version sends nothing", func(_ *testing.T, e *reminderWorkerEnv) int64 { return e.version - 1 },
			nil, 1, nil, 0, false, `"outcome":"stale"`},
		{"a deleted document sends nothing", func(t *testing.T, e *reminderWorkerEnv) int64 {
			require.NoError(t, e.repo.DeleteUserData(t.Context(), secretDoc.UserID))
			return e.version
		}, nil, 1, nil, 0, false, `"outcome":"stale"`},
		{"a sent reminder is not sent again", func(t *testing.T, e *reminderWorkerEnv) int64 {
			_, err := e.rem.MarkReminderSent(t.Context(), secretDoc.UserID, secretDoc.ID, e.version, e.now)
			require.NoError(t, err)
			return e.version
		}, nil, 1, nil, 0, true, `"outcome":"stale"`},
		{"after downtime past the expiry day: closed, nothing sent", func(_ *testing.T, e *reminderWorkerEnv) int64 {
			e.now = time.Date(2027, 2, 1, 0, 0, 0, 0, e.now.Location())
			return e.version
		}, nil, 1, nil, 0, true, `"outcome":"lapsed"`},
		{"late within the expiry day: sent", func(_ *testing.T, e *reminderWorkerEnv) int64 {
			e.now = time.Date(2027, 1, 31, 23, 0, 0, 0, e.now.Location())
			return e.version
		}, nil, 1, nil, 1, true, "expiry reminder sent"},
		{"chat refused: closed, not retried", nil, fmt.Errorf("send reminder: %w", docsbot.ErrChatUnreachable),
			1, nil, 0, true, "expiry reminder undeliverable"},
		{"transient failure: retried", nil, boom, 1, boom, 0, false, "expiry reminder retry"},
		{"the last but one is retried too", nil, boom, reminderAttempts - 1, boom, 0, false, "expiry reminder retry"},
		{"edited while its retries go on", func(_ *testing.T, e *reminderWorkerEnv) int64 { return e.version - 1 },
			boom, 7, nil, 0, false, `"outcome":"stale"`},
		{"deleted while its retries go on", func(t *testing.T, e *reminderWorkerEnv) int64 {
			require.NoError(t, e.rem.DeleteReminder(t.Context(), secretDoc.UserID, secretDoc.ID))
			return e.version
		}, boom, 7, nil, 0, false, `"outcome":"stale"`},
		{"last attempt closes the reminder", nil, boom, reminderAttempts, boom, 0, true, "expiry reminder failed permanently"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newReminderWorkerEnv(t)
			version := e.version
			if tt.prepare != nil {
				version = tt.prepare(t, e)
			}
			e.notify.err = tt.notifyErr
			log, buf := debugJSONLog()
			w := &reminderWorker{svc: e.svc, notify: e.notify, log: log}

			err := w.Work(t.Context(), e.job(version, tt.attempt))

			require.ErrorIs(t, err, tt.wantErr)
			require.Equal(t, tt.wantSent, e.notify.sent)
			row, ok := e.rem.Get(secretDoc.ID)
			if ok {
				require.Equal(t, tt.wantClosed, !row.SentAt.IsZero(), "closed")
			}
			require.Contains(t, buf.String(), tt.wantLog)
			requireNoLeaks(t, buf.String())

			if tt.wantErr == nil && tt.wantSent == 1 {
				require.NoError(t, w.Work(t.Context(), e.job(version, 1)), "the same job again")
				require.Equal(t, 1, e.notify.sent, "repeated work sends nothing")
			}
		})
	}
}

// A job inserted with River's default limit of five keeps it: its fifth attempt is
// the last and closes the reminder.
func TestReminderWorker_jobOfTheOldLimit(t *testing.T) {
	for attempt, closed := range map[int]bool{4: false, 5: true} {
		e := newReminderWorkerEnv(t)
		e.notify.err = errors.New("telegram down")
		job := e.job(e.version, attempt)
		job.MaxAttempts = 5

		err := (&reminderWorker{svc: e.svc, notify: e.notify, log: slog.New(slog.DiscardHandler)}).Work(t.Context(), job)

		require.ErrorIs(t, err, e.notify.err)
		row, ok := e.rem.Get(secretDoc.ID)
		require.True(t, ok)
		require.Equal(t, closed, !row.SentAt.IsZero(), "attempt %d", attempt)
	}
}
