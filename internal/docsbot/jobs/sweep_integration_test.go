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

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/jobs"
	"github.com/alexe0110/most-app/internal/docsbot/postgres"
	"github.com/alexe0110/most-app/internal/platform/db/dbtest"
	pjobs "github.com/alexe0110/most-app/internal/platform/jobs"
)

// disconnectingDrive disconnects through the real OAuthStore, as the
// production storage adapter does via oauth.Service, minus provider HTTP.
type disconnectingDrive struct {
	*countingDrive
	store *postgres.OAuthStore
}

func (d *disconnectingDrive) Disconnect(ctx context.Context, user docsbot.UserID) error {
	provider := string(docsbot.ProviderGoogle)
	grant, err := d.store.BeginDisconnect(ctx, string(user), docsbot.BotName, provider)
	if err != nil {
		return err
	}
	return d.store.CompleteDisconnect(ctx, string(user), docsbot.BotName, provider, grant)
}

// Disconnect with a queued job and documents in pending/uploading: the storage
// adapter removes the job and the documents fall back to none, so nothing is
// uploaded afterwards.
func TestDisconnect_resetsQueuedAndUploading(t *testing.T) {
	storage := &disconnectingDrive{countingDrive: &countingDrive{}}
	pool, user, id, svc, spy, enq, start := setupSweep(t, storage, "none", "0 seconds", "active")
	inserter, err := pjobs.NewInserter(pool, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	storage.store = postgres.NewOAuthStore(pool, jobs.NewQueue(inserter))

	require.NoError(t, enqueueUpload(t.Context(), pool, enq, user, id))
	var uploadingID string
	require.NoError(t, pool.QueryRow(t.Context(),
		`insert into documents (user_id, status, kind, category, title, tg_file_id, tg_file_unique_id, backup_status)
		 values ($1::uuid, 'saved', 'document', 'other', 't', 'f2', 'u2', 'uploading') returning id::text`, string(user)).Scan(&uploadingID))

	require.NoError(t, svc.Disconnect(t.Context(), user))
	start()
	awaitQueueDrained(t, pool) // a job left behind by Disconnect would have uploaded by now

	status, _ := backupState(t, pool, id)
	require.Equal(t, "none", status)
	status, _ = backupState(t, pool, docsbot.DocumentID(uploadingID))
	var reason string
	require.NoError(t, pool.QueryRow(t.Context(), "select backup_reason from documents where id = $1::uuid", uploadingID).Scan(&reason))
	require.Equal(t, "failed", status)
	require.Equal(t, "uncertain", reason)
	require.Zero(t, storage.count())
	require.Empty(t, spy.seen())
}

// setupSweep is setupUpload plus a service to sweep with. It puts the seeded
// document into the given backup_status and age, and creates the user's Drive
// integration with integrationStatus ("" means no integration row); Google stays
// the chosen cloud unless there is no integration or it is disconnected, like
// OAuthStore does. start runs the upload queue.
func setupSweep(t *testing.T, storage docsbot.Storage, backup, age, integrationStatus string) (pool *pgxpool.Pool, user docsbot.UserID, id docsbot.DocumentID, svc *docsbot.Service, spy *spyNotifier, enq *postgres.Documents, start func()) {
	t.Helper()
	pool, user, id, spy, enq, queue := setupUpload(t, storage, slog.New(slog.DiscardHandler))
	svc = newService(pool, enq, jobs.NewQueue(queue.Inserter), storage)

	ctx := t.Context()
	_, err := pool.Exec(ctx, `update documents set backup_status = $2, updated_at = now() - $3::interval where id = $1::uuid`,
		string(id), backup, age)
	require.NoError(t, err)
	if integrationStatus != "" {
		connectGoogle(t, pool, string(user), integrationStatus)
	} else {
		_, err = pool.Exec(ctx, `delete from integrations where user_id = $1::uuid and bot = 'docs' and provider = 'google'`, string(user))
		require.NoError(t, err)
	}
	if integrationStatus == "" || integrationStatus == "disconnected" {
		_, err = pool.Exec(ctx, `delete from docs_settings where user_id = $1::uuid`, string(user))
		require.NoError(t, err)
	}
	return pool, user, id, svc, spy, enq, func() { startQueue(t, queue) }
}

func TestSweepStuckUploads_requeuesStaleAndBacksUp(t *testing.T) {
	pool, _, id, svc, _, _, start := setupSweep(t, &countingDrive{}, "uploading", "31 minutes", "active")

	res, err := svc.SweepStuckUploads(t.Context())
	require.NoError(t, err)
	require.Equal(t, 1, res.Found)
	require.Equal(t, 1, res.Requeued)
	require.Empty(t, res.Failed)

	start()
	require.Eventually(t, func() bool {
		status, _ := backupState(t, pool, id)
		return status == "backed_up"
	}, 10*time.Second, 100*time.Millisecond)
}

func TestSweepStuckUploads_liveJobDedups(t *testing.T) {
	storage := &countingDrive{}
	pool, user, id, svc, _, enq, start := setupSweep(t, storage, "none", "0 seconds", "active")

	// The queue is not started, so the enqueued job stays live.
	require.NoError(t, enqueueUpload(t.Context(), pool, enq, user, id))
	_, err := pool.Exec(t.Context(), `update documents set updated_at = now() - interval '31 minutes' where id = $1::uuid`, string(id))
	require.NoError(t, err)

	res, err := svc.SweepStuckUploads(t.Context())
	require.NoError(t, err)
	require.Equal(t, 1, res.Requeued)

	start()
	require.Eventually(t, func() bool {
		status, _ := backupState(t, pool, id)
		return status == "backed_up"
	}, 10*time.Second, 100*time.Millisecond)
	awaitQueueDrained(t, pool) // a wrongly inserted second job would have run by now
	require.Equal(t, 1, storage.count())
}

type idleSweeper struct{}

func (idleSweeper) SweepStuckUploads(context.Context) (docsbot.SweepResult, error) {
	return docsbot.SweepResult{}, nil
}

type idlePurger struct{}

func (idlePurger) PurgeStalePending(context.Context) (docsbot.PurgeResult, error) {
	return docsbot.PurgeResult{}, nil
}

// The sweep and the purge are periodic: without the registered worker and the
// run-on-start flag nothing would ever recover a stuck upload or delete a stale
// pending document. Only River's elected leader schedules them, so a second
// worker process does not run them again.
func TestPeriodicJobs_runOnStart(t *testing.T) {
	for _, clients := range []int{1, 2} {
		t.Run(fmt.Sprintf("%d clients", clients), func(t *testing.T) {
			pool := dbtest.New(t)
			log := slog.New(slog.DiscardHandler)
			inserter, err := pjobs.NewInserter(pool, log)
			require.NoError(t, err)
			for range clients {
				workers := river.NewWorkers()
				sweep := jobs.RegisterSweepUploads(workers, log, idleSweeper{}, &spyNotifier{}, inserter)
				purge := jobs.RegisterPurgePending(workers, log, idlePurger{})
				queue, err := pjobs.New(pool, log, workers, nil, sweep, purge)
				require.NoError(t, err)
				startQueue(t, queue)
			}

			count := func(kind, state string) int {
				var n int
				if err := pool.QueryRow(t.Context(),
					`select count(*) from river_job where kind = $1 and ($2 = '' or state::text = $2)`, kind, state).Scan(&n); err != nil {
					return -1
				}
				return n
			}
			for _, kind := range []string{jobs.SweepUploadsArgs{}.Kind(), jobs.PurgePendingArgs{}.Kind()} {
				require.Eventually(t, func() bool { return count(kind, "completed") == 1 }, 10*time.Second, 50*time.Millisecond, kind)
			}
			// A non-leader inserting its own run-on-start job would do so right after its start.
			require.Never(t, func() bool {
				return count(jobs.SweepUploadsArgs{}.Kind(), "") > 1 || count(jobs.PurgePendingArgs{}.Kind(), "") > 1
			}, 2*time.Second, 100*time.Millisecond)
		})
	}
}

func TestCloudQueueOldestWaitingJobAge(t *testing.T) {
	pool := dbtest.New(t)
	ctx := t.Context()
	inserter, err := pjobs.NewInserter(pool, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	age, err := inserter.OldestWaitingJobAge(ctx, jobs.UploadQueue)
	require.NoError(t, err)
	require.Zero(t, age)

	// Creation time is deliberately out of ID and scheduling order.
	now := time.Now().UTC()
	for _, tt := range []struct {
		args      river.JobArgs
		queue     string
		created   time.Time
		scheduled time.Time
	}{
		{jobs.StorageSyncArgs{DocumentID: "newer"}, jobs.UploadQueue, now.Add(-2 * time.Minute), now},
		{jobs.StorageTrashArgs{DocumentID: "older"}, jobs.UploadQueue, now.Add(-time.Hour), now.Add(time.Hour)},
		{jobs.SweepUploadsArgs{}, river.QueueDefault, now.Add(-2 * time.Hour), now},
	} {
		res, err := inserter.Insert(ctx, tt.args, &river.InsertOpts{Queue: tt.queue, ScheduledAt: tt.scheduled})
		require.NoError(t, err)
		_, err = pool.Exec(ctx, "update river_job set created_at = $2 where id = $1", res.Job.ID, tt.created)
		require.NoError(t, err)
	}

	age, err = inserter.OldestWaitingJobAge(ctx, jobs.UploadQueue)
	require.NoError(t, err)
	require.InDelta(t, time.Hour.Seconds(), age.Seconds(), 5, "scheduled trash is the oldest pending cloud job")
}
