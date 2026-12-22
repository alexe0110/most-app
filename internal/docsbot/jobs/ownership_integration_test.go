//go:build integration

package jobs_test

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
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

// ownerDrive uploads at once, except for the blocked owner, whose uploads wait
// for release. It records the order of finished uploads and every owner's peak
// number of uploads in flight.
type ownerDrive struct {
	fakeDrive
	blocked  docsbot.UserID
	entered  chan struct{}
	release  chan struct{}
	once     sync.Once
	mu       sync.Mutex
	order    []docsbot.DocumentID
	inflight map[docsbot.UserID]int
	peak     map[docsbot.UserID]int
}

func newOwnerDrive(blocked docsbot.UserID) *ownerDrive {
	return &ownerDrive{blocked: blocked, entered: make(chan struct{}), release: make(chan struct{}),
		inflight: map[docsbot.UserID]int{}, peak: map[docsbot.UserID]int{}}
}

func (d *ownerDrive) Upload(ctx context.Context, user docsbot.UserID, in docsbot.StorageUpload) (docsbot.RemoteFile, error) {
	d.mu.Lock()
	d.inflight[user]++
	d.peak[user] = max(d.peak[user], d.inflight[user])
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		d.inflight[user]--
		d.mu.Unlock()
	}()
	if user == d.blocked {
		d.once.Do(func() { close(d.entered) })
		select {
		case <-d.release:
		case <-ctx.Done():
			return docsbot.RemoteFile{}, ctx.Err()
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.order = append(d.order, docsbot.DocumentID(in.DocID))
	return docsbot.RemoteFile{ID: "drive-" + in.DocID}, nil
}

func (d *ownerDrive) uploaded() []docsbot.DocumentID {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]docsbot.DocumentID(nil), d.order...)
}

func (d *ownerDrive) peakOf(user docsbot.UserID) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.peak[user]
}

// capacityClient is one worker process: its own service, owner gate and River
// client with one cloud worker, as CLOUD_WORKERS=1 runs in production.
type capacityClient struct {
	queue *pjobs.Client
	docs  *postgres.Documents
	svc   *docsbot.Service
}

func newCapacityClient(t *testing.T, pool *pgxpool.Pool, storage docsbot.Storage, perOwner int) capacityClient {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	inserter, err := pjobs.NewInserter(pool, log)
	require.NoError(t, err)
	jq := jobs.NewQueue(inserter)
	docs := postgres.NewDocuments(pool, jq)
	svc := newService(pool, docs, jq, storage)
	gate := jobs.NewOwnerGate(docs.CloudLocks(), perOwner)
	workers := river.NewWorkers()
	jobs.RegisterUploadDocument(workers, log, svc, &spyNotifier{}, gate)
	jobs.RegisterStorageSync(workers, log, svc, quietSyncNotifier{}, gate)
	jobs.RegisterStorageTrash(workers, log, svc, &keptNotifier{}, gate)
	queue, err := pjobs.New(pool, log, workers, map[string]river.QueueConfig{jobs.UploadQueue: {MaxWorkers: 1}})
	require.NoError(t, err)
	return capacityClient{queue: queue, docs: docs, svc: svc}
}

// seedOwner adds a user with Google connected and n saved documents.
func seedOwner(t *testing.T, pool *pgxpool.Pool, tgID int64, n int) (docsbot.UserID, []docsbot.DocumentID) {
	t.Helper()
	var uid string
	require.NoError(t, pool.QueryRow(t.Context(), `insert into users (tg_user_id) values ($1) returning id::text`, tgID).Scan(&uid))
	chooseGoogle(t, pool, uid)
	connectGoogle(t, pool, uid, "active")
	ids := make([]docsbot.DocumentID, n)
	for i := range ids {
		var did string
		require.NoError(t, pool.QueryRow(t.Context(),
			`insert into documents (user_id, status, kind, category, title, tg_file_id, tg_file_unique_id)
			 values ($1::uuid, 'saved', 'document', 'other', 'Doc', $2, $2) returning id::text`,
			uid, fmt.Sprintf("file-%d-%d", tgID, i)).Scan(&did))
		ids[i] = docsbot.DocumentID(did)
	}
	return docsbot.UserID(uid), ids
}

func enqueueAll(t *testing.T, c capacityClient, pool *pgxpool.Pool, user docsbot.UserID, ids ...docsbot.DocumentID) {
	t.Helper()
	for _, id := range ids {
		require.NoError(t, enqueueUpload(t.Context(), pool, c.docs, user, id))
	}
}

func jobPriorities(t *testing.T, pool *pgxpool.Pool, user docsbot.UserID) []int {
	t.Helper()
	rows, err := pool.Query(t.Context(), `select priority from river_job where args->>'UserID' = $1 order by id`, string(user))
	require.NoError(t, err)
	var out []int
	for rows.Next() {
		var p int
		require.NoError(t, rows.Scan(&p))
		out = append(out, p)
	}
	require.NoError(t, rows.Err())
	return out
}

func awaitBackedUp(t *testing.T, pool *pgxpool.Pool, wait time.Duration, ids ...docsbot.DocumentID) {
	t.Helper()
	require.Eventually(t, func() bool {
		for _, id := range ids {
			if status, _ := backupState(t, pool, id); status != "backed_up" {
				return false
			}
		}
		return true
	}, wait, 50*time.Millisecond)
}

func TestCloudFairness_secondOwnerOvertakesBacklog(t *testing.T) {
	pool := dbtest.New(t)
	storage := newOwnerDrive("")
	c := newCapacityClient(t, pool, storage, 1)
	a, backlog := seedOwner(t, pool, 1, 5)
	b, single := seedOwner(t, pool, 2, 1)
	enqueueAll(t, c, pool, a, backlog...)
	enqueueAll(t, c, pool, b, single...)
	require.Equal(t, []int{1, 1, 1, 3, 3}, jobPriorities(t, pool, a), "the backlog beyond the burst is demoted")
	require.Equal(t, []int{1}, jobPriorities(t, pool, b))

	startQueue(t, c.queue)

	awaitBackedUp(t, pool, 15*time.Second, append(backlog, single...)...)
	want := []docsbot.DocumentID{backlog[0], backlog[1], backlog[2], single[0], backlog[3], backlog[4]}
	require.Equal(t, want, storage.uploaded(), "the second owner's file overtakes the demoted backlog")
}

func TestCloudCapacity_secondOwnerProgressesWhileFirstStalled(t *testing.T) {
	pool := dbtest.New(t)
	a, aDocs := seedOwner(t, pool, 1, 2)
	b, bDocs := seedOwner(t, pool, 2, 2)
	storage := newOwnerDrive(a)
	first := newCapacityClient(t, pool, storage, 1)
	second := newCapacityClient(t, pool, storage, 1)
	enqueueAll(t, first, pool, a, aDocs...)
	enqueueAll(t, first, pool, b, bDocs[0])

	startQueue(t, first.queue)
	var released sync.Once
	unblock := func() { released.Do(func() { close(storage.release) }) }
	t.Cleanup(unblock) // runs before the queue's cleanup stops it
	waitCloudBarrier(t, storage.entered)
	require.NoError(t, second.queue.Start(t.Context()))
	secondStopped := false
	t.Cleanup(func() {
		if !secondStopped {
			stopQueue(t, second.queue)
		}
	})

	// The other client is refused A's only slot, snoozes A's second job and
	// takes B's.
	awaitBackedUp(t, pool, 15*time.Second, bDocs[0])
	require.Equal(t, 1, storage.peakOf(a), "the owner cap holds across clients")
	require.Equal(t, []docsbot.DocumentID{bDocs[0]}, storage.uploaded())

	// Roll back to one consumer: the snoozed job and new ones stay in the
	// database and the remaining client works them.
	stopQueue(t, second.queue)
	secondStopped = true
	unblock()
	enqueueAll(t, first, pool, b, bDocs[1])
	awaitBackedUp(t, pool, 45*time.Second, append(aDocs, bDocs[1])...)
	require.Equal(t, 1, storage.peakOf(a))
}

func TestCloudCapacity_sameDocumentNeverRunsTwice(t *testing.T) {
	storage := &cloudDrive{fakeDrive: fakeDrive{}, entered: make(chan struct{}), release: make(chan struct{})}
	e := setupSync(t, storage)
	// Two slots per owner, so only the document lock keeps the two syncs apart.
	first := newCapacityClient(t, e.pool, storage, 2)
	second := newCapacityClient(t, e.pool, storage, 2)
	startQueue(t, first.queue)
	startQueue(t, second.queue)
	var released sync.Once
	defer released.Do(func() { close(storage.release) })

	_, err := first.svc.Rename(t.Context(), e.user, e.id, "Первое")
	require.NoError(t, err)
	waitCloudBarrier(t, storage.entered)
	_, err = first.svc.Rename(t.Context(), e.user, e.id, "Второе")
	require.NoError(t, err)
	// River keeps a snooze no longer than its scheduler interval available, not
	// scheduled, so the snooze counter is the state-independent evidence.
	require.Eventually(t, func() bool {
		var snoozed int
		err := e.pool.QueryRow(t.Context(),
			`select count(*) from river_job where kind = 'storage_sync' and coalesce((metadata->>'snoozes')::int, 0) > 0`).Scan(&snoozed)
		return err == nil && snoozed > 0
	}, 10*time.Second, 50*time.Millisecond, "the second sync is snoozed on the document lock")
	require.Empty(t, storage.placed(), "no second cloud call while the first owns the document")

	released.Do(func() { close(storage.release) })
	require.Eventually(t, func() bool { return len(storage.placed()) == 2 }, 30*time.Second, 50*time.Millisecond)
	require.Equal(t, []string{"Первое.pdf", "Второе.pdf"}, storage.placed())
}

func stopQueue(t *testing.T, queue *pjobs.Client) {
	t.Helper()
	stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	require.NoError(t, queue.Stop(stopCtx))
}
