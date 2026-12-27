//go:build integration

package jobs_test

import (
	"context"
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

func startSecondSyncClient(t *testing.T, e syncEnv, storage docsbot.Storage) {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	inserter, err := pjobs.NewInserter(e.pool, log)
	require.NoError(t, err)
	jq := jobs.NewQueue(inserter)
	svc := newService(e.pool, postgres.NewDocuments(e.pool, jq), jq, storage)
	workers := river.NewWorkers()
	jobs.RegisterUploadDocument(workers, log, svc, &spyNotifier{}, nil)
	jobs.RegisterStorageSync(workers, log, svc, quietSyncNotifier{}, nil)
	jobs.RegisterStorageTrash(workers, log, svc, e.kept, nil)
	queue, err := pjobs.New(e.pool, log, workers, map[string]river.QueueConfig{jobs.UploadQueue: {MaxWorkers: 1}})
	require.NoError(t, err)
	startQueue(t, queue)
}

func waitCloudBarrier(t *testing.T, entered <-chan struct{}) {
	t.Helper()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("cloud operation did not start")
	}
}

func TestStorageSync_twoClientsPreserveLatestRename(t *testing.T) {
	storage := &cloudDrive{fakeDrive: fakeDrive{}, entered: make(chan struct{}), release: make(chan struct{})}
	e := setupSync(t, storage)
	startQueue(t, e.queue)
	startSecondSyncClient(t, e, storage)
	_, err := e.svc.Rename(t.Context(), e.user, e.id, "Первое")
	require.NoError(t, err)
	defer func() {
		select {
		case <-storage.release:
		default:
			close(storage.release)
		}
	}()
	waitCloudBarrier(t, storage.entered)
	_, err = e.svc.Rename(t.Context(), e.user, e.id, "Второе")
	require.NoError(t, err)
	// The edit made during the in-flight push is requeued when that push completes.
	require.Empty(t, storage.placed(), "second client must not reach the cloud while first owns the document")
	close(storage.release)
	require.Eventually(t, func() bool { return e.syncStatus(t) == "ok" && len(storage.placed()) == 2 }, 15*time.Second, 50*time.Millisecond)
	awaitQueueDrained(t, e.pool)
	require.Equal(t, []string{"Первое.pdf", "Второе.pdf"}, storage.placed())
	var title, remote string
	require.NoError(t, e.pool.QueryRow(t.Context(), `select title, remote_id from documents where id=$1::uuid`, string(e.id)).Scan(&title, &remote))
	require.Equal(t, "Второе", title)
	require.Equal(t, "remote-1", remote)
}

func TestStorageTrash_duplicateJobsAcrossClients(t *testing.T) {
	storage := &cloudDrive{fakeDrive: fakeDrive{}}
	e := setupSync(t, storage)
	jq := jobs.NewQueue(e.queue.Inserter)
	binding := docsbot.Binding{Provider: docsbot.ProviderGoogle, Active: true, Account: testAccount, Generation: 1}
	ctx := docsbot.WithBinding(t.Context(), binding)
	ref := docsbot.RemoteRef{DocID: e.id, RemoteID: "remote-1", Account: testAccount}
	_, err := e.svc.Delete(t.Context(), e.user, e.id)
	require.NoError(t, err)
	for range 2 {
		require.NoError(t, pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error { return jq.InsertTrash(ctx, tx, e.user, docsbot.ProviderGoogle, ref) }))
	}
	require.Equal(t, 1, e.jobCount(t, "storage_trash", ""))
	startQueue(t, e.queue)
	startSecondSyncClient(t, e, storage)
	awaitQueueDrained(t, e.pool)
	require.Equal(t, []string{"remote-1"}, storage.trashed())
	require.Zero(t, e.kept.count())
	// The completed River row still proves this deletion had a cleanup attempt.
	require.NoError(t, pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error { return jq.InsertTrash(ctx, tx, e.user, docsbot.ProviderGoogle, ref) }))
	require.Equal(t, 1, e.jobCount(t, "storage_trash", ""))
}

func TestStorageSync_disconnectDuringRemoteCall(t *testing.T) {
	storage := &cloudDrive{fakeDrive: fakeDrive{}, entered: make(chan struct{}), release: make(chan struct{})}
	e := setupSync(t, storage)
	startQueue(t, e.queue)
	startSecondSyncClient(t, e, storage)
	_, err := e.svc.Rename(t.Context(), e.user, e.id, "Изменено")
	require.NoError(t, err)
	defer func() {
		select {
		case <-storage.release:
		default:
			close(storage.release)
		}
	}()
	waitCloudBarrier(t, storage.entered)
	_, err = e.pool.Exec(t.Context(), `update integrations set account_key='account-b', generation=generation+1 where user_id=$1::uuid and bot='docs' and provider='google'`, string(e.user))
	require.NoError(t, err)
	close(storage.release)
	awaitQueueDrained(t, e.pool)
	require.Equal(t, []string{"Изменено.pdf"}, storage.placed())
	var reason *string
	require.NoError(t, e.pool.QueryRow(t.Context(), `select sync_reason from documents where id=$1::uuid`, string(e.id)).Scan(&reason))
	require.NotEqual(t, "ok", e.syncStatus(t), "old account must not complete a new binding")
}

type blockedUploadDrive struct {
	fakeDrive
	entered chan struct{}
	release chan struct{}
	mu      sync.Mutex
	calls   int
	names   []string
}

func (d *blockedUploadDrive) Upload(ctx context.Context, user docsbot.UserID, input docsbot.StorageUpload) (docsbot.RemoteFile, error) {
	d.mu.Lock()
	d.calls++
	d.mu.Unlock()
	close(d.entered)
	select {
	case <-d.release:
		return d.fakeDrive.Upload(ctx, user, input)
	case <-ctx.Done():
		return docsbot.RemoteFile{}, ctx.Err()
	}
}

func (d *blockedUploadDrive) Place(_ context.Context, _ docsbot.UserID, input docsbot.Placement) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.names = append(d.names, input.Name)
	return input.RemoteID, nil
}

func TestUpload_twoClientsEditAndSweepWhileUploading(t *testing.T) {
	storage := &blockedUploadDrive{entered: make(chan struct{}), release: make(chan struct{})}
	pool, user, id, _, repo, queue := setupUpload(t, storage, slog.New(slog.DiscardHandler))
	log := slog.New(slog.DiscardHandler)
	inserter, err := pjobs.NewInserter(pool, log)
	require.NoError(t, err)
	jq := jobs.NewQueue(inserter)
	svc := newService(pool, postgres.NewDocuments(pool, jq), jq, storage)
	workers := river.NewWorkers()
	jobs.RegisterUploadDocument(workers, log, svc, &spyNotifier{}, nil)
	jobs.RegisterStorageSync(workers, log, svc, quietSyncNotifier{}, nil)
	jobs.RegisterStorageTrash(workers, log, svc, &keptNotifier{}, nil)
	second, err := pjobs.New(pool, log, workers, map[string]river.QueueConfig{jobs.UploadQueue: {MaxWorkers: 1}})
	require.NoError(t, err)
	startQueue(t, queue)
	startQueue(t, second)
	var released sync.Once
	defer released.Do(func() { close(storage.release) })
	require.NoError(t, enqueueUpload(t.Context(), pool, repo, user, id))
	waitCloudBarrier(t, storage.entered)
	_, err = svc.Rename(t.Context(), user, id, "Новое")
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), `update documents set updated_at=now()-interval '2 hours' where id=$1::uuid`, string(id))
	require.NoError(t, err)
	sweep, err := svc.SweepStuckUploads(t.Context())
	require.NoError(t, err)
	require.GreaterOrEqual(t, sweep.Busy, 1)
	require.Empty(t, sweep.Failed)
	released.Do(func() { close(storage.release) })
	require.Eventually(t, func() bool {
		var status string
		err := pool.QueryRow(t.Context(), `select sync_status from documents where id=$1::uuid`, string(id)).Scan(&status)
		return err == nil && status == "ok" && len(storage.placements()) > 0
	}, 15*time.Second, 50*time.Millisecond)
	awaitQueueDrained(t, pool)
	storage.mu.Lock()
	defer storage.mu.Unlock()
	require.Equal(t, 1, storage.calls)
	require.Equal(t, []string{"Новое.pdf"}, storage.names)
	status, remote := backupState(t, pool, id)
	require.Equal(t, "backed_up", status)
	require.Equal(t, "drive-1", remote)
}

func (d *blockedUploadDrive) placements() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.names...)
}

type blockedReplaceDrive struct {
	*cloudDrive
	enteredReplace chan struct{}
	releaseReplace chan struct{}
	muReplace      sync.Mutex
	replaces       int
}

func (d *blockedReplaceDrive) Replace(ctx context.Context, _ docsbot.UserID, _ docsbot.Replacement) (docsbot.ReplacementResult, error) {
	d.muReplace.Lock()
	d.replaces++
	d.muReplace.Unlock()
	close(d.enteredReplace)
	select {
	case <-d.releaseReplace:
		return docsbot.ReplacementResult{RemoteID: "remote-1", Placed: true}, nil
	case <-ctx.Done():
		return docsbot.ReplacementResult{}, ctx.Err()
	}
}

func TestStorageSync_replaceThenDeleteAcrossClients(t *testing.T) {
	storage := &blockedReplaceDrive{cloudDrive: &cloudDrive{fakeDrive: fakeDrive{}}, enteredReplace: make(chan struct{}), releaseReplace: make(chan struct{})}
	e := setupSync(t, storage)
	reply, err := e.svc.ReplaceContent(t.Context(), e.user, e.id, docsbot.IncomingFile{Kind: docsbot.KindDocument, FileID: "new", FileUniqueID: "new", MIME: "application/pdf"})
	require.NoError(t, err)
	require.IsType(t, docsbot.Replaced{}, reply)
	startQueue(t, e.queue)
	startSecondSyncClient(t, e, storage)
	var released sync.Once
	defer released.Do(func() { close(storage.releaseReplace) })
	waitCloudBarrier(t, storage.enteredReplace)
	deleted, err := e.svc.Delete(t.Context(), e.user, e.id)
	require.NoError(t, err)
	require.True(t, deleted.Unconfirmed)
	require.True(t, deleted.RemoteKept)
	require.Zero(t, e.jobCount(t, "storage_trash", ""))
	require.Empty(t, storage.trashed())
	released.Do(func() { close(storage.releaseReplace) })
	awaitQueueDrained(t, e.pool)
	require.Empty(t, storage.trashed())
	storage.muReplace.Lock()
	require.Equal(t, 1, storage.replaces)
	storage.muReplace.Unlock()
	var count int
	require.NoError(t, e.pool.QueryRow(t.Context(), `select count(*) from documents where id=$1::uuid`, string(e.id)).Scan(&count))
	require.Zero(t, count)
}

type perUserBarrierDrive struct {
	fakeDrive
	blocked docsbot.UserID
	entered chan struct{}
	release chan struct{}
	mu      sync.Mutex
	users   []docsbot.UserID
}

func (d *perUserBarrierDrive) Place(ctx context.Context, user docsbot.UserID, p docsbot.Placement) (string, error) {
	if user == d.blocked {
		close(d.entered)
		select {
		case <-d.release:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	d.mu.Lock()
	d.users = append(d.users, user)
	d.mu.Unlock()
	return p.RemoteID, nil
}

func TestStorageSync_otherUserProgressesWhileFirstBlocked(t *testing.T) {
	storage := &perUserBarrierDrive{entered: make(chan struct{}), release: make(chan struct{})}
	e := setupSync(t, storage)
	storage.blocked = e.user
	var uid, did string
	require.NoError(t, e.pool.QueryRow(t.Context(), `insert into users (tg_user_id) values (2) returning id::text`).Scan(&uid))
	chooseGoogle(t, e.pool, uid)
	connectGoogle(t, e.pool, uid, "active")
	require.NoError(t, e.pool.QueryRow(t.Context(), `insert into documents (user_id, status, kind, category, title, tg_file_id, tg_file_unique_id, backup_status, remote_id, backup_provider, backup_account, mime_type) values ($1::uuid, 'saved', 'document', 'other', 'Initial', 'file-2', 'unique-2', 'backed_up', 'remote-2', 'google', $2, 'application/pdf') returning id::text`, uid, testAccount).Scan(&did))
	startQueue(t, e.queue)
	startSecondSyncClient(t, e, storage)
	var released sync.Once
	defer released.Do(func() { close(storage.release) })
	_, err := e.svc.Rename(t.Context(), e.user, e.id, "First")
	require.NoError(t, err)
	waitCloudBarrier(t, storage.entered)
	_, err = e.svc.Rename(t.Context(), docsbot.UserID(uid), docsbot.DocumentID(did), "Second")
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		storage.mu.Lock()
		defer storage.mu.Unlock()
		return len(storage.users) == 1 && storage.users[0] == docsbot.UserID(uid)
	}, 10*time.Second, 50*time.Millisecond)
	released.Do(func() { close(storage.release) })
	awaitQueueDrained(t, e.pool)
	storage.mu.Lock()
	defer storage.mu.Unlock()
	require.Equal(t, []docsbot.UserID{docsbot.UserID(uid), e.user}, storage.users)
}

func TestStorageSync_restartWithInflightClaimRequiresManualRecovery(t *testing.T) {
	storage := &cloudDrive{fakeDrive: fakeDrive{}}
	e := setupSync(t, storage)
	_, err := e.svc.Rename(t.Context(), e.user, e.id, "First rename")
	require.NoError(t, err)

	// The original process committed its claim and disappeared without
	// recording the outcome of the remote request.
	repo := postgres.NewDocuments(e.pool, jobs.NewQueue(e.queue.Inserter))
	owned, release, err := repo.LockCloudWork(t.Context(), e.user, e.id)
	require.NoError(t, err)
	defer func() { release() }()
	doc, err := repo.DocumentByID(owned, e.user, e.id)
	require.NoError(t, err)
	won, err := repo.ClaimRemoteSync(owned, e.user, doc)
	require.NoError(t, err)
	require.True(t, won)
	// Stop owning this document before starting the replacement client.
	release()
	release = func() {}
	startSecondSyncClient(t, e, storage)
	awaitQueueDrained(t, e.pool)
	current, err := repo.DocumentByID(t.Context(), e.user, e.id)
	require.NoError(t, err)
	require.Equal(t, docsbot.SyncFailed, current.SyncStatus)
	require.Equal(t, docsbot.SyncReasonUncertain, current.SyncReason)
	require.Empty(t, storage.placed(), "recovery cannot repeat the uncertain remote write")
	require.Equal(t, 1, e.jobCount(t, "storage_sync", "completed"))
	require.ErrorIs(t, e.svc.RetrySync(t.Context(), e.user, e.id), docsbot.ErrNotRetryable)
}
