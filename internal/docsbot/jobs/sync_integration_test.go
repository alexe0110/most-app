//go:build integration

package jobs_test

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/jobs"
	"github.com/alexe0110/most-app/internal/docsbot/postgres"
	"github.com/alexe0110/most-app/internal/platform/db/dbtest"
	pjobs "github.com/alexe0110/most-app/internal/platform/jobs"
)

// cloudDrive records placed names and trashes; Place can block to hold a sync "running".
type cloudDrive struct {
	fakeDrive
	mu      sync.Mutex
	names   []string
	trashes []string
	entered chan struct{} // closed-over signal: first Place started
	release chan struct{} // when non-nil the first Place waits for it
	once    sync.Once
}

func (d *cloudDrive) Place(_ context.Context, _ docsbot.UserID, p docsbot.Placement) (string, error) {
	d.once.Do(func() {
		if d.entered != nil {
			close(d.entered)
		}
		if d.release != nil {
			<-d.release
		}
	})
	d.mu.Lock()
	defer d.mu.Unlock()
	d.names = append(d.names, p.Name)
	return p.RemoteID, nil
}

func (d *cloudDrive) Trash(_ context.Context, _ docsbot.UserID, file docsbot.RemoteRef) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.trashes = append(d.trashes, file.RemoteID)
	return nil
}

func (d *cloudDrive) trashed() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.trashes...)
}

func (d *cloudDrive) placed() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.names...)
}

// quietSyncNotifier drops the notices: these tests check the queue, not what
// the user is told (covered by the sync worker unit tests).
type quietSyncNotifier struct{}

func (quietSyncNotifier) SyncOutcome(context.Context, docsbot.UserID, docsbot.DocumentID) error {
	return nil
}

func (quietSyncNotifier) SyncDone(context.Context, docsbot.UserID, docsbot.DocumentID) error {
	return nil
}

func (quietSyncNotifier) Reconnect(context.Context, docsbot.UserID) error { return nil }

func (quietSyncNotifier) RemoteKept(context.Context, docsbot.UserID, docsbot.Provider) error {
	return nil
}

// keptNotifier counts the "file stays in the cloud" notices of the trash worker.
type keptNotifier struct {
	quietSyncNotifier
	mu   sync.Mutex
	kept int
}

func (n *keptNotifier) RemoteKept(context.Context, docsbot.UserID, docsbot.Provider) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.kept++
	return nil
}

func (n *keptNotifier) count() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.kept
}

type syncEnv struct {
	pool  *pgxpool.Pool
	svc   *docsbot.Service
	queue *pjobs.Client
	user  docsbot.UserID
	id    docsbot.DocumentID
	kept  *keptNotifier // trash worker notices
}

// setupSync seeds a backed-up document and wires the sync and trash workers
// without starting the queue.
func setupSync(t *testing.T, storage docsbot.Storage) syncEnv {
	t.Helper()
	ctx := t.Context()
	pool := dbtest.New(t)
	log := slog.New(slog.DiscardHandler)

	var uid, did string
	require.NoError(t, pool.QueryRow(ctx, `insert into users (tg_user_id) values (1) returning id::text`).Scan(&uid))
	chooseGoogle(t, pool, uid)
	connectGoogle(t, pool, uid, "active")
	// The copy predates accounts: the sync proves its owner before changing it.
	require.NoError(t, pool.QueryRow(ctx,
		`insert into documents (user_id, status, kind, category, title, tg_file_id, tg_file_unique_id, backup_status, remote_id, backup_provider, mime_type)
		 values ($1::uuid, 'saved', 'document', 'other', 'Старое', 'file', 'uniq', 'backed_up', 'remote-1', 'google', 'application/pdf') returning id::text`, uid).Scan(&did))

	inserter, err := pjobs.NewInserter(pool, log)
	require.NoError(t, err)
	jq := jobs.NewQueue(inserter)
	svc := newService(pool, postgres.NewDocuments(pool, jq), jq, storage)
	workers := river.NewWorkers()
	jobs.RegisterUploadDocument(workers, log, svc, &spyNotifier{}, nil)
	jobs.RegisterStorageSync(workers, log, svc, quietSyncNotifier{}, nil)
	kept := &keptNotifier{}
	jobs.RegisterStorageTrash(workers, log, svc, kept, nil)
	queue, err := pjobs.New(pool, log, workers, map[string]river.QueueConfig{jobs.UploadQueue: {MaxWorkers: 1}})
	require.NoError(t, err)
	return syncEnv{pool: pool, svc: svc, queue: queue, user: docsbot.UserID(uid), id: docsbot.DocumentID(did), kept: kept}
}

func (e syncEnv) syncStatus(t *testing.T) string {
	t.Helper()
	var s string
	require.NoError(t, e.pool.QueryRow(t.Context(), `select sync_status from documents where id = $1::uuid`, string(e.id)).Scan(&s))
	return s
}

func (e syncEnv) jobCount(t *testing.T, kind, state string) int {
	t.Helper()
	var n int
	require.NoError(t, e.pool.QueryRow(t.Context(),
		`select count(*) from river_job where kind = $1 and ($2 = '' or state::text = $2)`, kind, state).Scan(&n))
	return n
}

func TestStorageSync_renameRunsAndMarksOK(t *testing.T) {
	storage := &cloudDrive{fakeDrive: fakeDrive{}}
	e := setupSync(t, storage)
	startQueue(t, e.queue)

	_, err := e.svc.Rename(t.Context(), e.user, e.id, "Договор")
	require.NoError(t, err)

	require.Eventually(t, func() bool { return e.syncStatus(t) == "ok" }, 10*time.Second, 100*time.Millisecond)
	require.Equal(t, []string{"Договор.pdf"}, storage.placed())
}

// Changes made before the worker picks the jobs up queue extra jobs, but the
// worker applies the latest state once; the rest are no-ops.
func TestStorageSync_queuedChangesApplyLatestOnce(t *testing.T) {
	storage := &cloudDrive{fakeDrive: fakeDrive{}}
	e := setupSync(t, storage)

	for _, title := range []string{"Первое", "Второе", "Третье"} {
		_, err := e.svc.Rename(t.Context(), e.user, e.id, title)
		require.NoError(t, err)
	}
	_, err := e.svc.Recategorize(t.Context(), e.user, e.id, docsbot.CatPassport)
	require.NoError(t, err)

	startQueue(t, e.queue)
	require.Eventually(t, func() bool { return e.syncStatus(t) == "ok" }, 10*time.Second, 100*time.Millisecond)
	require.Equal(t, []string{"Третье.pdf"}, storage.placed())
}

// A rename that arrives while a sync is running must queue a follow-up job
// (the running one may have read the old title), and the end state matches the
// newest title.
func TestStorageSync_changeDuringRunningSyncQueuesFollowUp(t *testing.T) {
	storage := &cloudDrive{fakeDrive: fakeDrive{}, entered: make(chan struct{}), release: make(chan struct{})}
	e := setupSync(t, storage)
	startQueue(t, e.queue)

	_, err := e.svc.Rename(t.Context(), e.user, e.id, "Первое")
	require.NoError(t, err)
	select {
	case <-storage.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("sync did not start")
	}
	require.Equal(t, 1, e.jobCount(t, "storage_sync", "running"))

	_, err = e.svc.Rename(t.Context(), e.user, e.id, "Второе")
	require.NoError(t, err)
	require.Equal(t, 1, e.jobCount(t, "storage_sync", "available"), "follow-up queued next to the running job")
	close(storage.release)

	require.Eventually(t, func() bool {
		return e.syncStatus(t) == "ok" && len(storage.placed()) >= 2
	}, 10*time.Second, 100*time.Millisecond)
	names := storage.placed()
	require.Equal(t, "Второе.pdf", names[len(names)-1], "the last sync applies the newest title")
}

// Deleting a backed-up document queues the trash job with the row deletion, the
// worker trashes that very Drive file, and a double tap queues nothing more.
func TestStorageTrash_deleteTrashesRemoteFile(t *testing.T) {
	storage := &cloudDrive{fakeDrive: fakeDrive{}}
	e := setupSync(t, storage)

	got, err := e.svc.Delete(t.Context(), e.user, e.id)
	require.NoError(t, err)
	require.Equal(t, docsbot.Deleted{}, got)
	require.Equal(t, 1, e.jobCount(t, "storage_trash", ""), "queued with the row deletion")
	var provider string
	require.NoError(t, e.pool.QueryRow(t.Context(), `select args->>'Provider' from river_job where kind = 'storage_trash'`).Scan(&provider))
	require.Equal(t, "google", provider, "the cloud comes from the deleted row")

	startQueue(t, e.queue)
	require.Eventually(t, func() bool { return len(storage.trashed()) == 1 }, 10*time.Second, 100*time.Millisecond)
	require.Equal(t, []string{"remote-1"}, storage.trashed())

	_, err = e.svc.Delete(t.Context(), e.user, e.id)
	require.ErrorIs(t, err, docsbot.ErrNotFound)
	awaitQueueDrained(t, e.pool)
	require.Equal(t, 1, e.jobCount(t, "storage_trash", ""), "the double tap queued no second job")
	require.Len(t, storage.trashed(), 1)
}

// A trash job for a file in another cloud than the user's chosen one touches no
// storage, as with no cloud at all: the job finishes and the user is told the
// file stays.
func TestStorageTrash_otherCloudIsLeftAlone(t *testing.T) {
	storage := &cloudDrive{fakeDrive: fakeDrive{}}
	e := setupSync(t, storage)
	jq := jobs.NewQueue(e.queue.Inserter)
	require.NoError(t, pgx.BeginFunc(t.Context(), e.pool, func(tx pgx.Tx) error {
		return jq.InsertTrash(t.Context(), tx, e.user, "yandex", docsbot.RemoteRef{DocID: "doc-y", RemoteID: "remote-y"})
	}))

	startQueue(t, e.queue)
	awaitQueueDrained(t, e.pool)
	require.Equal(t, 1, e.jobCount(t, "storage_trash", "completed"))
	require.Empty(t, storage.trashed())
	require.Equal(t, 1, e.kept.count(), "the user is told the file stays")
}
