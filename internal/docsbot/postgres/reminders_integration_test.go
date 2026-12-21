//go:build integration

package postgres_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/postgres"
	"github.com/alexe0110/most-app/internal/platform/db/dbtest"
)

// reminderJobs records the reminder jobs scheduled in the transaction, or
// fails the insert with err.
type reminderJobs struct {
	mu  sync.Mutex
	got []docsbot.Reminder
	err error
}

func (j *reminderJobs) InsertReminder(_ context.Context, _ pgx.Tx, _ docsbot.UserID, r docsbot.Reminder) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.err != nil {
		return j.err
	}
	j.got = append(j.got, r)
	return nil
}

type reminderEnv struct {
	pool *pgxpool.Pool
	repo *adapters
	rem  *postgres.Reminders
	jobs *reminderJobs
	a, b docsbot.UserID
}

func newReminderEnv(t *testing.T) reminderEnv {
	t.Helper()
	pool := dbtest.New(t)
	e := reminderEnv{pool: pool, repo: newAdapters(pool, noJobs{}), jobs: &reminderJobs{}}
	e.rem = postgres.NewReminders(pool, e.jobs)
	e.a = docsbot.UserID(makeUser(t, e.repo, 900).ID.String())
	e.b = docsbot.UserID(makeUser(t, e.repo, 901).ID.String())
	return e
}

func plan(doc docsbot.DocumentID, date docsbot.Date, lead int) docsbot.ReminderPlan {
	return docsbot.ReminderPlan{Doc: doc, ExpiresOn: date, LeadDays: lead, RemindAt: time.Date(date.Year, date.Month, date.Day-lead, 5, 0, 0, 0, time.UTC)}
}

// A reminder is set only on the owner's document, with its job in the same
// transaction; each write is a new version, also after a delete.
func TestReminders_setScopedVersioned(t *testing.T) {
	e := newReminderEnv(t)
	ctx := t.Context()
	doc := titled(t, e.repo, e.a, "r1", "Паспорт")
	date := docsbot.Date{Year: 2027, Month: 12, Day: 31}

	_, err := e.rem.SetReminder(ctx, e.b, plan(doc.ID, date, 30))
	require.ErrorIs(t, err, docsbot.ErrNotFound, "another user's document")
	require.Empty(t, e.jobs.got)

	first, err := e.rem.SetReminder(ctx, e.a, plan(doc.ID, date, 30))
	require.NoError(t, err)
	require.Equal(t, []docsbot.Reminder{first}, e.jobs.got, "the job carries the stored version")
	got, ok, err := e.rem.Reminder(ctx, e.a, doc.ID)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, date, got.ExpiresOn)
	require.Equal(t, 30, got.LeadDays)
	require.True(t, plan(doc.ID, date, 30).RemindAt.Equal(got.RemindAt))
	_, ok, err = e.rem.Reminder(ctx, e.b, doc.ID)
	require.NoError(t, err)
	require.False(t, ok, "scoped by user")

	sent, err := e.rem.MarkReminderSent(ctx, e.a, doc.ID, first.Version, time.Now())
	require.NoError(t, err)
	require.True(t, sent)
	second, err := e.rem.SetReminder(ctx, e.a, plan(doc.ID, date, 7))
	require.NoError(t, err)
	require.Greater(t, second.Version, first.Version)
	require.True(t, second.SentAt.IsZero(), "an edit reopens it")

	require.NoError(t, e.rem.DeleteReminder(ctx, e.a, doc.ID))
	third, err := e.rem.SetReminder(ctx, e.a, plan(doc.ID, date, 7))
	require.NoError(t, err)
	require.Greater(t, third.Version, second.Version, "a deleted and set again reminder never reuses a version")
}

// The row and its job commit together: a failed job insert leaves neither the
// new reminder nor the change of an existing one.
func TestReminders_failedScheduleRollsBack(t *testing.T) {
	e := newReminderEnv(t)
	ctx := t.Context()
	doc := titled(t, e.repo, e.a, "r1", "Паспорт")
	date := docsbot.Date{Year: 2027, Month: 12, Day: 31}
	e.jobs.err = errBoom

	_, err := e.rem.SetReminder(ctx, e.a, plan(doc.ID, date, 30))
	require.ErrorIs(t, err, errBoom)
	_, ok, err := e.rem.Reminder(ctx, e.a, doc.ID)
	require.NoError(t, err)
	require.False(t, ok, "no row without its job")

	e.jobs.err = nil
	kept, err := e.rem.SetReminder(ctx, e.a, plan(doc.ID, date, 30))
	require.NoError(t, err)
	e.jobs.err = errBoom
	_, err = e.rem.SetReminder(ctx, e.a, plan(doc.ID, date, 7))
	require.ErrorIs(t, err, errBoom)
	got, _, err := e.rem.Reminder(ctx, e.a, doc.ID)
	require.NoError(t, err)
	require.Equal(t, kept, got, "the old version stands")
}

// A job finds its reminder only while it is that version, open, and its
// document and owner live; closing it is guarded the same way.
func TestReminders_dueAndSentGuardedByVersion(t *testing.T) {
	e := newReminderEnv(t)
	ctx := t.Context()
	doc := titled(t, e.repo, e.a, "r1", "Паспорт")
	r, err := e.rem.SetReminder(ctx, e.a, plan(doc.ID, docsbot.Date{Year: 2027, Month: 12, Day: 31}, 0))
	require.NoError(t, err)

	_, err = e.rem.DueReminder(ctx, e.a, doc.ID, r.Version-1)
	require.ErrorIs(t, err, docsbot.ErrNotFound, "a stale version")
	_, err = e.rem.DueReminder(ctx, e.b, doc.ID, r.Version)
	require.ErrorIs(t, err, docsbot.ErrNotFound, "another user")
	due, err := e.rem.DueReminder(ctx, e.a, doc.ID, r.Version)
	require.NoError(t, err)
	require.Equal(t, r, due)

	sent, err := e.rem.MarkReminderSent(ctx, e.a, doc.ID, r.Version-1, time.Now())
	require.NoError(t, err)
	require.False(t, sent, "a stale version closes nothing")
	sent, err = e.rem.MarkReminderSent(ctx, e.a, doc.ID, r.Version, time.Now())
	require.NoError(t, err)
	require.True(t, sent)
	sent, err = e.rem.MarkReminderSent(ctx, e.a, doc.ID, r.Version, time.Now())
	require.NoError(t, err)
	require.False(t, sent, "closed once")
	_, err = e.rem.DueReminder(ctx, e.a, doc.ID, r.Version)
	require.ErrorIs(t, err, docsbot.ErrNotFound, "a closed reminder is not due")

	other := titled(t, e.repo, e.a, "r2", "Полис")
	r2, err := e.rem.SetReminder(ctx, e.a, plan(other.ID, docsbot.Date{Year: 2027, Month: 12, Day: 31}, 0))
	require.NoError(t, err)
	_, err = e.pool.Exec(ctx, `update users set deleted_at = now() where id = $1::uuid`, string(e.a))
	require.NoError(t, err)
	_, err = e.rem.DueReminder(ctx, e.a, other.ID, r2.Version)
	require.ErrorIs(t, err, docsbot.ErrNotFound, "a soft-deleted owner gets nothing")
}

// A reminder lives as long as its document; deleting the user's data takes
// every reminder of theirs and leaves the other user's.
func TestReminders_goWithDocumentAndUserData(t *testing.T) {
	e := newReminderEnv(t)
	ctx := t.Context()
	date := docsbot.Date{Year: 2027, Month: 12, Day: 31}
	deleted := titled(t, e.repo, e.a, "r1", "Удалю")
	kept := titled(t, e.repo, e.a, "r2", "Оставлю")
	others := titled(t, e.repo, e.b, "r3", "Чужой")
	for _, s := range []struct {
		user docsbot.UserID
		doc  docsbot.DocumentID
	}{{e.a, deleted.ID}, {e.a, kept.ID}, {e.b, others.ID}} {
		_, err := e.rem.SetReminder(ctx, s.user, plan(s.doc, date, 0))
		require.NoError(t, err)
	}
	count := func(user docsbot.UserID) int {
		var n int
		require.NoError(t, e.pool.QueryRow(ctx, `select count(*) from document_reminders where user_id = $1::uuid`, string(user)).Scan(&n))
		return n
	}

	_, err := e.repo.DeleteDocument(ctx, e.a, deleted.ID, docsbot.Binding{})
	require.NoError(t, err)
	require.Equal(t, 1, count(e.a), "the document took its reminder")

	require.NoError(t, e.repo.DeleteUserData(ctx, e.a))
	require.Zero(t, count(e.a))
	require.Equal(t, 1, count(e.b))
}

// The upcoming list starts at the given day, soonest first, then by document
// id, with the titles; the count goes through the same rows.
func TestReminders_upcoming(t *testing.T) {
	e := newReminderEnv(t)
	ctx := t.Context()
	set := func(title string, date docsbot.Date) {
		doc := titled(t, e.repo, e.a, title, title)
		_, err := e.rem.SetReminder(ctx, e.a, plan(doc.ID, date, 0))
		require.NoError(t, err)
	}
	set("Вчера", docsbot.Date{Year: 2027, Month: 1, Day: 9})
	for i := range 3 {
		set(fmt.Sprintf("Тот же день %d", i), docsbot.Date{Year: 2027, Month: 2, Day: 1})
	}
	set("Раньше", docsbot.Date{Year: 2027, Month: 1, Day: 10})
	from := docsbot.Date{Year: 2027, Month: 1, Day: 10}

	list, err := e.rem.UpcomingReminders(ctx, e.a, from, 3)
	require.NoError(t, err)
	n, err := e.rem.CountUpcomingReminders(ctx, e.a, from)
	require.NoError(t, err)

	require.Equal(t, 4, n)
	require.Len(t, list, 3)
	require.Equal(t, "Раньше", list[0].Title, "today counts")
	require.Equal(t, from, list[0].ExpiresOn)
	require.Less(t, string(list[1].DocID), string(list[2].DocID), "equal dates by document id")
	other, err := e.rem.UpcomingReminders(ctx, e.b, from, 10)
	require.NoError(t, err)
	require.Empty(t, other)
}
