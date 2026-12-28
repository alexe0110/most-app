//go:build integration

package jobs_test

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/db/dbtest"
	"github.com/alexe0110/most-app/internal/platform/jobs"
)

// okArgs is a trivial job used to prove enqueue, processing and durability.
type okArgs struct{}

func (okArgs) Kind() string { return "test_ok" }

type okWorker struct {
	river.WorkerDefaults[okArgs]
	done chan struct{}
}

func (w *okWorker) Work(context.Context, *river.Job[okArgs]) error {
	if w.done != nil {
		w.done <- struct{}{}
	}
	return nil
}

// flakyArgs fails on its first two attempts and succeeds on the third, with an
// immediate retry so the test does not wait for the real backoff.
type flakyArgs struct{}

func (flakyArgs) Kind() string { return "test_flaky" }

type flakyWorker struct {
	river.WorkerDefaults[flakyArgs]
	succeeded chan int
}

func (*flakyWorker) NextRetry(*river.Job[flakyArgs]) time.Time { return time.Now() }

func (w *flakyWorker) Work(_ context.Context, job *river.Job[flakyArgs]) error {
	if job.Attempt < 3 {
		return fmt.Errorf("deliberate failure on attempt %d", job.Attempt)
	}
	w.succeeded <- job.Attempt
	return nil
}

// uplArgs mimics docsbot's upload_document job: its args carry a UserID so the
// cancellation path can filter by it.
type uplArgs struct {
	UserID     string
	DocumentID string
}

func (uplArgs) Kind() string { return "upload_document" }

type uplWorker struct {
	river.WorkerDefaults[uplArgs]
}

func (uplWorker) Work(context.Context, *river.Job[uplArgs]) error { return nil }

func discardLog() *slog.Logger { return slog.New(slog.DiscardHandler) }

// startedClient builds a client, starts it and stops it on cleanup.
func startedClient(t *testing.T, pool *pgxpool.Pool, workers *river.Workers) *jobs.Client {
	t.Helper()
	c, err := jobs.New(pool, discardLog(), workers, nil)
	require.NoError(t, err)
	require.NoError(t, c.Start(t.Context()))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		require.NoError(t, c.Stop(ctx))
	})
	return c
}

func countRiverJobs(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()
	var n int
	require.NoError(t, pool.QueryRow(t.Context(), `select count(*) from river_job`).Scan(&n))
	return n
}

func TestClientStoppedTracksLifecycle(t *testing.T) {
	pool := dbtest.New(t)
	workers := river.NewWorkers()
	river.AddWorker(workers, &okWorker{})
	c, err := jobs.New(pool, discardLog(), workers, nil)
	require.NoError(t, err)
	require.Nil(t, c.Stopped())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	require.NoError(t, c.Start(ctx))
	stopped := c.Stopped()
	require.NotNil(t, stopped)
	select {
	case <-stopped:
		t.Fatal("queue already stopped")
	default:
	}
	cancel()
	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		t.Fatal("queue did not stop")
	}
}

// TestClient_retriesUntilSuccess covers: a job failing twice runs on the third
// attempt.
func TestClient_retriesUntilSuccess(t *testing.T) {
	pool := dbtest.New(t)
	ctx := t.Context()

	succeeded := make(chan int, 1)
	workers := river.NewWorkers()
	river.AddWorker(workers, &flakyWorker{succeeded: succeeded})

	queue := startedClient(t, pool, workers)
	_, err := queue.Insert(ctx, flakyArgs{}, nil)
	require.NoError(t, err)

	select {
	case attempt := <-succeeded:
		require.Equal(t, 3, attempt, "job must succeed on its third attempt")
	case <-time.After(10 * time.Second):
		t.Fatal("flaky job never completed")
	}
}

// TestInserter_jobsAreWorkedByFullClient covers: an insert-only client accepts a
// kind it has no worker for, stores the same max_attempts as the full client,
// can cancel queued jobs, and the jobs it leaves are worked by the full client.
func TestInserter_jobsAreWorkedByFullClient(t *testing.T) {
	pool := dbtest.New(t)
	ctx := t.Context()

	inserter, err := jobs.NewInserter(pool, discardLog())
	require.NoError(t, err)

	_, err = inserter.Insert(ctx, uplArgs{UserID: "gone", DocumentID: "doc"}, nil)
	require.NoError(t, err)
	n, err := inserter.DeleteJobsByArg(ctx, "upload_document", "UserID", "gone")
	require.NoError(t, err)
	require.Equal(t, 1, n)

	done := make(chan struct{}, 1)
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	_, err = inserter.InsertTx(ctx, tx, okArgs{}, nil)
	require.NoError(t, err)
	require.NoError(t, tx.Commit(ctx))

	var maxAttempts int
	require.NoError(t, pool.QueryRow(ctx, `select max_attempts from river_job where kind = 'test_ok'`).Scan(&maxAttempts))
	require.Equal(t, 5, maxAttempts)

	workers := river.NewWorkers()
	river.AddWorker(workers, &okWorker{done: done})
	startedClient(t, pool, workers)

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("job inserted by the inserter was not worked")
	}
}

// TestClient_insertTxRollback covers: a job enqueued in a transaction that
// rolls back never reaches the queue; the same enqueue committed does.
func TestClient_insertTxRollback(t *testing.T) {
	pool := dbtest.New(t)
	ctx := t.Context()

	workers := river.NewWorkers()
	river.AddWorker(workers, &okWorker{})
	queue, err := jobs.New(pool, discardLog(), workers, nil) // not started: we test insertion only
	require.NoError(t, err)

	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	_, err = queue.InsertTx(ctx, tx, okArgs{}, nil)
	require.NoError(t, err)
	require.NoError(t, tx.Rollback(ctx))
	require.Equal(t, 0, countRiverJobs(t, pool), "rolled-back job must not appear")

	tx2, err := pool.Begin(ctx)
	require.NoError(t, err)
	_, err = queue.InsertTx(ctx, tx2, okArgs{}, nil)
	require.NoError(t, err)
	require.NoError(t, tx2.Commit(ctx))
	require.Equal(t, 1, countRiverJobs(t, pool), "committed job must appear")
}

// TestInserter_insertTxRollback covers: the insert-only client enqueues inside the
// caller's transaction, so a rollback leaves no job behind (what the document
// queue relies on when its own write fails).
func TestInserter_insertTxRollback(t *testing.T) {
	pool := dbtest.New(t)
	ctx := t.Context()
	inserter, err := jobs.NewInserter(pool, discardLog())
	require.NoError(t, err)

	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	_, err = inserter.InsertTx(ctx, tx, okArgs{}, nil)
	require.NoError(t, err)
	require.NoError(t, tx.Rollback(ctx))

	require.Equal(t, 0, countRiverJobs(t, pool))
}

// TestClient_restartDoesNotLoseJobs covers: a job inserted by a client that
// never ran (a crash before processing) is picked up by a fresh client.
func TestClient_restartDoesNotLoseJobs(t *testing.T) {
	pool := dbtest.New(t)
	ctx := t.Context()

	// Client A enqueues a job and is never started.
	workersA := river.NewWorkers()
	river.AddWorker(workersA, &okWorker{})
	crashed, err := jobs.New(pool, discardLog(), workersA, nil)
	require.NoError(t, err)
	_, err = crashed.Insert(ctx, okArgs{}, nil)
	require.NoError(t, err)

	// Client B starts on the same database and must process the persisted job.
	done := make(chan struct{}, 1)
	workersB := river.NewWorkers()
	river.AddWorker(workersB, &okWorker{done: done})
	startedClient(t, pool, workersB)

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("persisted job was lost across restart")
	}
}

// runPeriodic starts a process with one periodic job, waits for the run its start
// schedules, not for the interval, and stops it.
func runPeriodic(t *testing.T, pool *pgxpool.Pool, kind string, register func(*river.Workers, *pgxpool.Pool, *slog.Logger) *river.PeriodicJob) {
	t.Helper()
	runs := func() int {
		return countRows(t, pool, `select count(*) from river_job where kind = $1 and state = 'completed'`, kind)
	}
	before := runs()
	workers := river.NewWorkers()
	queue, err := jobs.New(pool, discardLog(), workers, nil, register(workers, pool, discardLog()))
	require.NoError(t, err)
	require.NoError(t, queue.Start(t.Context()))
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		require.NoError(t, queue.Stop(stopCtx))
	}()
	require.Eventually(t, func() bool { return runs() == before+1 }, 20*time.Second, 50*time.Millisecond, "%s runs on start", kind)
}

// TestPurgeUsers covers: purge_users, run by its own schedule as a process starts,
// deletes a soft-deleted user and cascades to its documents, while leaving other
// users and their documents intact. The next start changes nothing.
func TestPurgeUsers(t *testing.T) {
	pool := dbtest.New(t)

	keptID := insertUser(t, pool, 1, false)
	delID := insertUser(t, pool, 2, true)
	insertDocument(t, pool, keptID, "kept")
	insertDocument(t, pool, delID, "doomed")
	insertEvent(t, pool, keptID, "old", "181 days")
	insertEvent(t, pool, keptID, "recent", "179 days")
	insertEvent(t, pool, keptID, "fresh", "0 days")
	insertEvent(t, pool, "", "old_anonymous", "200 days")
	insertEvent(t, pool, "", "fresh_anonymous", "1 day")
	insertFeedback(t, pool, keptID, 1, "181 days")
	insertFeedback(t, pool, keptID, 2, "179 days")

	for range 2 {
		runPeriodic(t, pool, jobs.PurgeUsersArgs{}.Kind(), jobs.RegisterPurgeUsers)
	}

	require.Equal(t, 0, countRows(t, pool, `select count(*) from users where id = $1::uuid`, delID), "soft-deleted user must be purged")
	require.Equal(t, 1, countRows(t, pool, `select count(*) from users where id = $1::uuid`, keptID), "kept user survives")
	require.Equal(t, 1, countRows(t, pool, `select count(*) from documents where user_id = $1::uuid`, keptID), "kept user's document survives")
	require.Equal(t, 0, countRows(t, pool, `select count(*) from documents where user_id = $1::uuid`, delID), "deleted user's document cascades")

	const byName = `select count(*) from events where name = $1`
	require.Equal(t, 0, countRows(t, pool, byName, "old"), "events past 180 days are purged")
	require.Equal(t, 1, countRows(t, pool, byName, "recent"), "younger events are kept")
	require.Equal(t, 1, countRows(t, pool, byName, "fresh"))
	require.Equal(t, 0, countRows(t, pool, byName, "old_anonymous"), "anonymous events expire too")
	require.Equal(t, 1, countRows(t, pool, byName, "fresh_anonymous"))

	const byMessage = `select count(*) from feedback_messages where chat_message_id = $1::bigint`
	require.Equal(t, 0, countRows(t, pool, byMessage, "1"), "feedback links past 180 days are purged")
	require.Equal(t, 1, countRows(t, pool, byMessage, "2"), "younger feedback links are kept")
}

// TestClient_deleteJobsByArg covers: cancelling one user's queued jobs of a kind
// removes exactly those, leaving other users' jobs of the same kind untouched.
func TestClient_deleteJobsByArg(t *testing.T) {
	pool := dbtest.New(t)
	ctx := t.Context()

	workers := river.NewWorkers()
	river.AddWorker(workers, &uplWorker{})
	queue, err := jobs.New(pool, discardLog(), workers, nil) // not started: jobs stay queued
	require.NoError(t, err)

	for _, uid := range []string{"user-a", "user-a", "user-b"} {
		_, err := queue.Insert(ctx, uplArgs{UserID: uid, DocumentID: "doc"}, nil)
		require.NoError(t, err)
	}

	n, err := queue.DeleteJobsByArg(ctx, "upload_document", "UserID", "user-a")
	require.NoError(t, err)
	require.Equal(t, 2, n, "both of user-a's jobs are removed")

	var remaining int
	require.NoError(t, pool.QueryRow(ctx,
		`select count(*) from river_job where kind = 'upload_document'`).Scan(&remaining))
	require.Equal(t, 1, remaining, "user-b's job remains")
}

func TestInserter_liveJobsAtLeastTx(t *testing.T) {
	pool := dbtest.New(t)
	ctx := t.Context()
	inserter, err := jobs.NewInserter(pool, discardLog())
	require.NoError(t, err)
	const queue = "cloud"
	insert := func(user, q string) int64 {
		res, err := inserter.Insert(ctx, uplArgs{UserID: user, DocumentID: fmt.Sprint(time.Now().UnixNano())}, &river.InsertOpts{Queue: q})
		require.NoError(t, err)
		return res.Job.ID
	}
	insert("user-a", queue)
	insert("user-a", queue)
	finished := insert("user-a", queue)
	insert("user-a", river.QueueDefault)
	insert("user-b", queue)
	_, err = pool.Exec(ctx, `update river_job set state = 'completed', finalized_at = now() where id = $1`, finished)
	require.NoError(t, err)

	tests := []struct {
		name string
		user string
		n    int
		want bool
	}{
		{"live jobs in the queue reach n", "user-a", 2, true},
		{"finished jobs and other queues do not count", "user-a", 3, false},
		{"another owner's jobs do not count", "user-b", 2, false},
		{"no jobs", "user-c", 1, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tx, err := pool.Begin(ctx)
			require.NoError(t, err)
			defer func() { require.NoError(t, tx.Rollback(ctx)) }()
			got, err := inserter.LiveJobsAtLeastTx(ctx, tx, queue, map[string]string{"UserID": tt.user}, tt.n)
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func insertUser(t *testing.T, pool *pgxpool.Pool, tgID int64, deleted bool) string {
	t.Helper()
	deletedAt := "null"
	if deleted {
		deletedAt = "now()"
	}
	var id string
	q := fmt.Sprintf(`insert into users (tg_user_id, deleted_at) values ($1, %s) returning id::text`, deletedAt)
	require.NoError(t, pool.QueryRow(t.Context(), q, tgID).Scan(&id))
	return id
}

func insertDocument(t *testing.T, pool *pgxpool.Pool, userID, uniq string) {
	t.Helper()
	_, err := pool.Exec(t.Context(),
		`insert into documents (user_id, status, kind, category, title, tg_file_id, tg_file_unique_id)
		 values ($1::uuid, 'pending', 'document', 'misc', 'title', 'file', $2)`,
		userID, uniq)
	require.NoError(t, err)
}

// insertEvent stores an event of the user that is age old; an empty userID makes
// it anonymous.
func insertEvent(t *testing.T, pool *pgxpool.Pool, userID, name, age string) {
	t.Helper()
	_, err := pool.Exec(t.Context(),
		`insert into events (user_id, bot, name, created_at) values (nullif($1, '')::uuid, 'docs', $2, now() - $3::interval)`,
		userID, name, age)
	require.NoError(t, err)
}

// insertFeedback stores a feedback link of the user that is age old.
func insertFeedback(t *testing.T, pool *pgxpool.Pool, userID string, msgID int, age string) {
	t.Helper()
	_, err := pool.Exec(t.Context(),
		`insert into feedback_messages (feedback_id, user_id, chat_id, chat_message_id, created_at)
		 values (uuid_generate_v7(), $1::uuid, -100, $2, now() - $3::interval)`,
		userID, msgID, age)
	require.NoError(t, err)
}

func countRows(t *testing.T, pool *pgxpool.Pool, query, arg string) int {
	t.Helper()
	var n int
	require.NoError(t, pool.QueryRow(t.Context(), query, arg).Scan(&n))
	return n
}

// TestClient_extraQueueKeepsDefault covers: a named queue passed to New runs
// next to the default one, so jobs on both queues are processed.
func TestClient_extraQueueKeepsDefault(t *testing.T) {
	pool := dbtest.New(t)
	ctx := t.Context()

	done := make(chan struct{}, 2)
	workers := river.NewWorkers()
	river.AddWorker(workers, &okWorker{done: done})
	queue, err := jobs.New(pool, discardLog(), workers, map[string]river.QueueConfig{"extra": {MaxWorkers: 1}})
	require.NoError(t, err)
	require.NoError(t, queue.Start(ctx))
	t.Cleanup(func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		require.NoError(t, queue.Stop(stopCtx))
	})

	_, err = queue.Insert(ctx, okArgs{}, nil)
	require.NoError(t, err)
	_, err = queue.Insert(ctx, okArgs{}, &river.InsertOpts{Queue: "extra"})
	require.NoError(t, err)

	for range 2 {
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("job on default or extra queue never ran")
		}
	}
}

// TestPurgeOAuthStates covers: purge_oauth_states, run by its own schedule as a
// process starts, removes expired states and keeps fresh ones, however often it runs.
func TestPurgeOAuthStates(t *testing.T) {
	pool := dbtest.New(t)
	ctx := t.Context()

	uid := insertUser(t, pool, 10, false)
	for state, expires := range map[string]string{"expired": "now() - interval '1 minute'", "fresh": "now() + interval '10 minutes'"} {
		_, err := pool.Exec(ctx, fmt.Sprintf(
			`insert into oauth_states (state, user_id, bot, verifier, expires_at) values ($1, $2::uuid, 'docs', 'v', %s)`, expires),
			state, uid)
		require.NoError(t, err)
	}

	for range 2 {
		runPeriodic(t, pool, jobs.PurgeOAuthStatesArgs{}.Kind(), jobs.RegisterPurgeOAuthStates)
	}

	require.Equal(t, 0, countRows(t, pool, `select count(*) from oauth_states where state = $1`, "expired"), "expired state must be purged")
	require.Equal(t, 1, countRows(t, pool, `select count(*) from oauth_states where state = $1`, "fresh"), "fresh state stays")
}
