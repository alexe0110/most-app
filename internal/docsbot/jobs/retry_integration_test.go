//go:build integration

package jobs_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/jobs"
)

// Several simultaneous taps on "Повторить" for a failed document must claim it
// once, queue one job and upload the file once.
func TestRetryBackup_simultaneousTapsUploadOnce(t *testing.T) {
	storage := &countingDrive{}
	pool, user, id, spy, enq, queue := setupUpload(t, storage, slog.New(slog.DiscardHandler))
	svc := newService(pool, enq, jobs.NewQueue(queue.Inserter), storage)
	_, err := pool.Exec(t.Context(), `update documents set backup_status = 'failed' where id = $1::uuid`, string(id))
	require.NoError(t, err)

	const taps = 10
	errs := make([]error, taps)
	var wg sync.WaitGroup
	for i := range taps {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = svc.RetryBackup(t.Context(), user, id, docsbot.CardMessage{})
		}()
	}
	wg.Wait()

	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
			continue
		}
		require.ErrorIs(t, err, docsbot.ErrNotRetryable)
	}
	require.Equal(t, 1, ok)

	startQueue(t, queue)
	require.Eventually(t, func() bool {
		status, _ := backupState(t, pool, id)
		return status == "backed_up"
	}, 10*time.Second, 100*time.Millisecond)
	require.Eventually(t, func() bool { return len(spy.seen()) >= 1 }, 5*time.Second, 50*time.Millisecond)
	awaitQueueDrained(t, pool) // a wrongly inserted second job would have run by now
	require.Equal(t, 1, storage.count())

	// A stale button on the now backed-up document is a quiet no-op.
	require.ErrorIs(t, svc.RetryBackup(t.Context(), user, id, docsbot.CardMessage{}), docsbot.ErrNotRetryable)
	status, _ := backupState(t, pool, id)
	require.Equal(t, "backed_up", status)
}

func TestYandexTerminalCopyOutcomesAreExcludedFromRetries(t *testing.T) {
	tests := []struct {
		name string
		run  func(*testing.T, *docsbot.Service, docsbot.UserID, docsbot.DocumentID) bool
	}{
		{"document retry", func(t *testing.T, svc *docsbot.Service, user docsbot.UserID, id docsbot.DocumentID) bool {
			err := svc.RetryBackup(t.Context(), user, id, docsbot.CardMessage{})
			if err != nil {
				require.ErrorIs(t, err, docsbot.ErrNotRetryable)
			}
			return err == nil
		}},
		{"retry failed uploads", func(t *testing.T, svc *docsbot.Service, user docsbot.UserID, _ docsbot.DocumentID) bool {
			_, queued, err := svc.RetryFailed(t.Context(), user, 100, 42)
			if err != nil { // Yandex Disk is chosen but not connected here
				require.ErrorIs(t, err, docsbot.ErrCloudNotReady)
			}
			return queued
		}},
		{"transfer saved documents", func(t *testing.T, svc *docsbot.Service, user docsbot.UserID, _ docsbot.DocumentID) bool {
			_, queued, err := svc.TransferSaved(t.Context(), user, 100, 42)
			if err != nil { // Yandex Disk is chosen but not connected here
				require.ErrorIs(t, err, docsbot.ErrCloudNotReady)
			}
			return queued
		}},
	}
	for _, tt := range tests {
		for _, reason := range []docsbot.BackupReason{docsbot.BackupReasonManual, docsbot.BackupReasonIndependent} {
			t.Run(tt.name+"/"+string(reason), func(t *testing.T) {
				e := newTxEnv(t)
				ctx := t.Context()
				id := e.seed(t, "saved", "failed", "ok")
				_, err := e.pool.Exec(ctx, `update documents set backup_reason = $1 where id = $2::uuid`, string(reason), string(id))
				require.NoError(t, err)
				_, err = e.pool.Exec(ctx, `update docs_settings set storage_provider = 'yandex' where user_id = $1::uuid`, string(e.user))
				require.NoError(t, err)
				svc := e.service(t, e.jq, true)
				before := e.snapshot(t, id)

				view, err := svc.Settings(ctx, e.user)
				require.NoError(t, err)
				require.Zero(t, view.Uploadable)
				require.False(t, tt.run(t, svc, e.user, id))
				require.Equal(t, before, e.snapshot(t, id))
				require.Zero(t, e.jobCount(t, ""))

				_, err = e.pool.Exec(ctx, `update docs_settings set storage_provider = 'google' where user_id = $1::uuid`, string(e.user))
				require.NoError(t, err)
				view, err = svc.Settings(ctx, e.user)
				require.NoError(t, err)
				require.Zero(t, view.Uploadable)
				require.False(t, tt.run(t, svc, e.user, id))
				require.Equal(t, before, e.snapshot(t, id))
				require.Zero(t, e.jobCount(t, jobs.UploadDocumentArgs{}.Kind()))
			})
		}
	}
}

// lostAnswerCloud loses the answer to the first file it is sent and knows it
// when asked again.
type lostAnswerCloud struct {
	fakeDrive
	mu    sync.Mutex
	sent  int
	early int      // repeats that only looked for the file and did not find it yet
	asked []string // locators of continued uploads
}

func (c *lostAnswerCloud) Upload(ctx context.Context, user docsbot.UserID, in docsbot.StorageUpload) (docsbot.RemoteFile, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sent++
	switch {
	case c.sent == 1:
		return docsbot.RemoteFile{}, fmt.Errorf("%w: connection reset", docsbot.ErrUploadUnclear)
	case !in.FindOnly:
		return docsbot.RemoteFile{}, errors.New("sent again while the first file may turn up")
	case c.early > 0:
		c.early--
		return docsbot.RemoteFile{}, docsbot.ErrUploadSettling
	}
	return c.fakeDrive.Upload(ctx, user, in)
}

// independentCloud is lostAnswerCloud as Yandex Disk.
type independentCloud struct{ lostAnswerCloud }

const reservedPath = "app:/Другое/file.pdf"

func (*independentCloud) PrepareUpload(context.Context, docsbot.UserID, docsbot.StorageUpload) (docsbot.PreparedUpload, error) {
	return docsbot.PreparedUpload{File: docsbot.RemoteFile{ID: reservedPath}, Href: "link"}, nil
}

func (c *independentCloud) PutIndependent(context.Context, docsbot.UserID, docsbot.PreparedUpload, docsbot.StorageUpload) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sent++
	return errors.New("connection reset")
}

func (c *independentCloud) ResumeIndependent(_ context.Context, _ docsbot.UserID, locator string, _ docsbot.StorageUpload) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.asked = append(c.asked, locator)
	return docsbot.ErrIndependentCopy
}

// A lost answer is settled by the next attempt of the same job, and the user
// hears only about the outcome.
func TestUploadDocument_lostAnswerIsSettledByNextAttempt(t *testing.T) {
	google, yandex := &lostAnswerCloud{}, &independentCloud{}
	tests := []struct {
		provider   docsbot.Provider
		storage    docsbot.Storage
		wantStatus string
		wantReason string
		wantRemote string
	}{
		{docsbot.ProviderGoogle, google, "backed_up", "", "drive-1"},
		{docsbot.ProviderYandex, yandex, "failed", "independent", reservedPath},
	}
	for _, tt := range tests {
		t.Run(string(tt.provider), func(t *testing.T) {
			ctx := t.Context()
			pool, user, id, spy, enq, queue := setupUpload(t, tt.storage, slog.New(slog.DiscardHandler))
			_, err := pool.Exec(ctx, `update docs_settings set storage_provider = $1`, string(tt.provider))
			require.NoError(t, err)
			_, err = pool.Exec(ctx, `update integrations set provider = $1`, string(tt.provider))
			require.NoError(t, err)
			startQueue(t, queue)
			require.NoError(t, enqueueUpload(ctx, pool, enq, user, id))

			require.Eventually(t, func() bool { return len(spy.seen()) > 0 }, 20*time.Second, 50*time.Millisecond)
			awaitQueueDrained(t, pool)

			var status, reason, remote string
			require.NoError(t, pool.QueryRow(ctx, `select backup_status, coalesce(backup_reason, ''), remote_id from documents where id = $1::uuid`, string(id)).
				Scan(&status, &reason, &remote))
			require.Equal(t, []string{tt.wantStatus, tt.wantReason, tt.wantRemote}, []string{status, reason, remote})
			require.Equal(t, []docsbot.DocumentID{id}, spy.seen(), "one notice, for the outcome")
			var attempts, jobsRun int
			require.NoError(t, pool.QueryRow(ctx, `select max(attempt), count(*) from river_job where kind = 'upload_document'`).Scan(&attempts, &jobsRun))
			require.Equal(t, 2, attempts)
			require.Equal(t, 1, jobsRun)
		})
	}
	require.Equal(t, 2, google.sent)
	require.Equal(t, 1, yandex.sent, "the reserved path is asked about, not sent to blindly")
	require.Equal(t, []string{reservedPath}, yandex.asked)
}

// While the first file may still turn up, the job waits aside: no attempt is
// spent, the wait is not started over, and nothing is told.
func TestUploadDocument_waitsForAnEarlierFile(t *testing.T) {
	ctx := t.Context()
	storage := &lostAnswerCloud{early: 1}
	pool, user, id, spy, enq, queue := setupUpload(t, storage, slog.New(slog.DiscardHandler))
	startQueue(t, queue)
	require.NoError(t, enqueueUpload(ctx, pool, enq, user, id))

	var left int // attempts
	var wait time.Duration
	require.Eventually(t, func() bool {
		var state string
		var at time.Time
		require.NoError(t, pool.QueryRow(ctx, `select state, max_attempts - attempt, scheduled_at from river_job where kind = 'upload_document'`).Scan(&state, &left, &at))
		wait = time.Until(at)
		return state == "scheduled"
	}, 20*time.Second, 50*time.Millisecond)
	require.InDelta(t, docsbot.UploadSettleTime.Seconds(), wait.Seconds(), 10)
	require.Equal(t, 4, left, "one attempt of five is spent")
	status, _ := backupState(t, pool, id)
	require.Equal(t, "uploading", status)
	require.Empty(t, spy.seen())

	_, err := pool.Exec(ctx, `update river_job set scheduled_at = now() where kind = 'upload_document'`)
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		status, _ := backupState(t, pool, id)
		return status == "backed_up"
	}, 20*time.Second, 50*time.Millisecond)
	require.Equal(t, 3, storage.sent)
}
