//go:build integration

package jobs_test

import (
	"context"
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

	for _, d := range []docsbot.DocumentID{id, docsbot.DocumentID(uploadingID)} {
		status, _ := backupState(t, pool, d)
		require.Equal(t, "none", status)
	}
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
// pending document.
func TestPeriodicJobs_runOnStart(t *testing.T) {
	pool := dbtest.New(t)
	log := slog.New(slog.DiscardHandler)
	workers := river.NewWorkers()
	sweep := jobs.RegisterSweepUploads(workers, log, idleSweeper{}, &spyNotifier{})
	purge := jobs.RegisterPurgePending(workers, log, idlePurger{})
	queue, err := pjobs.New(pool, log, workers, nil, sweep, purge)
	require.NoError(t, err)

	startQueue(t, queue)

	for _, kind := range []string{jobs.SweepUploadsArgs{}.Kind(), jobs.PurgePendingArgs{}.Kind()} {
		require.Eventually(t, func() bool {
			var n int
			err := pool.QueryRow(t.Context(), `select count(*) from river_job where kind = $1 and state = 'completed'`, kind).Scan(&n)
			return err == nil && n == 1
		}, 10*time.Second, 50*time.Millisecond, kind)
	}
}
