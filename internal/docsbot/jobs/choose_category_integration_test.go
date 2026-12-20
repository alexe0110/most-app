//go:build integration

package jobs_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/jobs"
	"github.com/alexe0110/most-app/internal/docsbot/postgres"
)

func TestChooseCategory_savesAndQueuesInOneTransaction(t *testing.T) {
	tests := []struct {
		name       string
		connected  bool
		size       int64
		wantBackup string
		wantJobs   int
	}{
		{"drive connected", true, 1 << 20, "pending", 1},
		{"drive not connected", false, 1 << 20, "none", 0},
		{"too large for drive stays in telegram", true, docsbot.MaxDriveBytes + 1, "too_large", 0},
		{"exactly the limit is uploaded", true, docsbot.MaxDriveBytes, "pending", 1},
		{"size unknown is uploaded", true, 0, "pending", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTxEnv(t)
			svc := e.service(t, e.jq, tt.connected)
			doc := e.receive(t, svc, "a", tt.size)

			saved, err := svc.ChooseCategory(t.Context(), e.user, doc.ID, docsbot.CatPassport)

			require.NoError(t, err)
			require.False(t, saved.Already)
			got, title := e.state(t, doc.ID)
			require.Equal(t, state{"saved", "passport", tt.wantBackup}, got)
			require.NotEmpty(t, title, "the default title is written with the choice")
			require.Equal(t, tt.wantJobs, e.jobCount(t, ""))
			require.Equal(t, tt.wantJobs, e.jobCount(t, jobs.UploadDocumentArgs{}.Kind()))

			again, err := svc.ChooseCategory(t.Context(), e.user, doc.ID, docsbot.CatMedical)
			require.NoError(t, err)
			require.True(t, again.Already, "second tap")
			got, _ = e.state(t, doc.ID)
			require.Equal(t, state{"saved", "passport", tt.wantBackup}, got, "the second tap changes nothing")
			require.Equal(t, tt.wantJobs, e.jobCount(t, ""))
		})
	}
}

func TestChooseCategory_parallelTapsQueueOneUpload(t *testing.T) {
	e := newTxEnv(t)
	svc := e.service(t, e.jq, true)
	doc := e.receive(t, svc, "a", 10)

	const taps = 8
	var (
		wg    sync.WaitGroup
		wins  atomic.Int32
		start = make(chan struct{})
	)
	for range taps {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			saved, err := svc.ChooseCategory(t.Context(), e.user, doc.ID, docsbot.CatPassport)
			assert.NoError(t, err)
			if !saved.Already {
				wins.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()

	require.EqualValues(t, 1, wins.Load())
	require.Equal(t, 1, e.jobCount(t, ""))
	got, _ := e.state(t, doc.ID)
	require.Equal(t, state{"saved", "passport", "pending"}, got)
}

// The upload job fails after the category, title and backup status were written:
// the document must be back to pending with no trace, so the next tap works.
func TestChooseCategory_failureBetweenStepsLeavesDocumentPending(t *testing.T) {
	e := newTxEnv(t)
	boom := errors.New("queue down")
	failing := e.service(t, failAfterInsert{JobInserter: e.jq, err: boom}, true)
	doc := e.receive(t, failing, "a", 10)
	before := e.snapshot(t, doc.ID)

	_, err := failing.ChooseCategory(t.Context(), e.user, doc.ID, docsbot.CatPassport)

	require.ErrorIs(t, err, boom)
	got, title := e.state(t, doc.ID)
	require.Equal(t, state{"pending", "", "none"}, got, "no saved-without-job")
	require.Empty(t, title)
	require.Equal(t, before, e.snapshot(t, doc.ID))
	require.Zero(t, e.jobCount(t, ""))

	healthy := e.service(t, e.jq, true)
	saved, err := healthy.ChooseCategory(t.Context(), e.user, doc.ID, docsbot.CatPassport)
	require.NoError(t, err)
	require.False(t, saved.Already)
	got, _ = e.state(t, doc.ID)
	require.Equal(t, state{"saved", "passport", "pending"}, got)
	require.Equal(t, 1, e.jobCount(t, ""))
}

func TestSaveChosen_guards(t *testing.T) {
	tests := []struct {
		name      string
		status    string
		foreign   bool // act as another user
		cancelled bool
		ownerGone bool // the owner deleted their data before the save
		backup    docsbot.BackupStatus
		wantSaved bool
		wantErr   bool
		wantState state // unused when the owner is gone: so is the document
		wantJobs  int
	}{
		{"saved without drive queues nothing", "pending", false, false, false, docsbot.BackupNone, true, false, state{"saved", "passport", "none"}, 0},
		{"too large queues nothing", "pending", false, false, false, docsbot.BackupTooLarge, true, false, state{"saved", "passport", "too_large"}, 0},
		{"already saved is a no-op", "saved", false, false, false, docsbot.BackupPending, false, false, state{"saved", "other", "none"}, 0},
		{"another user's document is a no-op", "pending", true, false, false, docsbot.BackupPending, false, false, state{"pending", "", "none"}, 0},
		{"cancelled context changes nothing", "pending", false, true, false, docsbot.BackupPending, false, true, state{"pending", "", "none"}, 0},
		{"unsupported backup status rolls back", "pending", false, false, false, docsbot.BackupFailed, false, true, state{"pending", "", "none"}, 0},
		{"deleted owner is a no-op", "pending", false, false, true, docsbot.BackupPending, false, false, state{}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTxEnv(t)
			id := e.seed(t, tt.status, "none", "ok")
			who := e.user
			if tt.foreign {
				who = e.newUser(t, 2)
			}
			if tt.ownerGone {
				require.NoError(t, e.docs(e.jq).DeleteUserData(t.Context(), e.user))
			}
			ctx := t.Context()
			if tt.cancelled {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}

			_, saved, err := e.docs(e.jq).SaveChosen(ctx, docsbot.SaveChoice{User: who, ID: id, Category: docsbot.CatPassport, Backup: tt.backup})

			require.Equal(t, tt.wantErr, err != nil)
			require.Equal(t, tt.wantSaved, saved)
			if tt.ownerGone {
				require.Equal(t, "gone", e.snapshot(t, id), "the save brings nothing back")
			} else {
				got, _ := e.state(t, id)
				require.Equal(t, tt.wantState, got)
			}
			require.Equal(t, tt.wantJobs, e.jobCount(t, ""))
		})
	}
}

func TestChooseCategory_racesWithAlbumDiscard(t *testing.T) {
	t.Run("category save commits first", func(t *testing.T) {
		e := newTxEnv(t)
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		id := e.albumOriginal(t)
		locked := make(chan uint32, 1)
		commit := make(chan struct{})
		svc := e.service(t, holdUploadCommit{JobInserter: e.jq, locked: locked, commit: commit}, true)
		saved := make(chan error, 1)
		go func() {
			_, err := svc.ChooseCategory(ctx, e.user, id, docsbot.CatReceipts)
			saved <- err
		}()
		var pid uint32
		select {
		case pid = <-locked:
		case err := <-saved:
			t.Fatalf("save returned before acquiring the row lock: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		type discardResult struct {
			count int
			err   error
		}
		discarded := make(chan discardResult, 1)
		go func() {
			n, err := svc.DiscardAlbum(ctx, e.user, "alb", []docsbot.DocumentID{id})
			discarded <- discardResult{n, err}
		}()
		waitForRowLock(t, ctx, e.pool, pid)
		close(commit)

		require.NoError(t, <-saved)
		got := <-discarded
		require.NoError(t, got.err)
		require.Zero(t, got.count)
		row, _ := e.state(t, id)
		require.Equal(t, state{"saved", "receipts", "pending"}, row)
		require.Equal(t, 1, e.jobCount(t, ""))
		require.Equal(t, 1, e.jobCount(t, (jobs.UploadDocumentArgs{}).Kind()))
	})

	t.Run("discard commits first", func(t *testing.T) {
		e := newTxEnv(t)
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		id := e.albumOriginal(t)
		tx, err := e.pool.Begin(ctx)
		require.NoError(t, err)
		defer func() { _ = tx.Rollback(t.Context()) }() // no-op after commit
		var uid, docID pgtype.UUID
		require.NoError(t, uid.Scan(string(e.user)))
		require.NoError(t, docID.Scan(string(id)))
		// Hold the real discard statement uncommitted until the save is blocked.
		n, err := postgres.New(tx).DeletePendingAlbumDocuments(ctx, postgres.DeletePendingAlbumDocumentsParams{
			UserID: uid, MediaGroupID: pgtype.Text{String: "alb", Valid: true}, DocumentIds: []pgtype.UUID{docID},
		})
		require.NoError(t, err)
		require.EqualValues(t, 1, n)
		svc := e.service(t, e.jq, true)
		type saveResult struct {
			saved docsbot.Saved
			err   error
		}
		saved := make(chan saveResult, 1)
		go func() {
			got, err := svc.ChooseCategory(ctx, e.user, id, docsbot.CatReceipts)
			saved <- saveResult{got, err}
		}()
		waitForRowLock(t, ctx, e.pool, tx.Conn().PgConn().PID())
		require.NoError(t, tx.Commit(ctx))

		got := <-saved
		require.ErrorIs(t, got.err, docsbot.ErrNotFound)
		require.Empty(t, got.saved.Doc.ID)
		require.Equal(t, "gone", e.snapshot(t, id))
		require.Zero(t, e.jobCount(t, ""))
	})
}

func (e txEnv) albumOriginal(t *testing.T) docsbot.DocumentID {
	t.Helper()
	adm, err := e.docs(e.jq).Admit(t.Context(), docsbot.IncomingFile{
		UserID: e.user, Kind: docsbot.KindPhoto, FileID: "a", FileUniqueID: "a", MediaGroupID: "alb",
	}, docsbot.IntakeLimits{MaxTotal: 1, MaxRecent: 1, MaxPending: 1})
	require.NoError(t, err)
	require.Equal(t, docsbot.AdmissionCreated, adm.Outcome)
	return adm.Doc.ID
}

type holdUploadCommit struct {
	postgres.JobInserter
	locked chan<- uint32
	commit <-chan struct{}
}

func (h holdUploadCommit) InsertUpload(ctx context.Context, tx pgx.Tx, user docsbot.UserID, id docsbot.DocumentID) (bool, error) {
	skipped, err := h.JobInserter.InsertUpload(ctx, tx, user, id)
	if err != nil {
		return false, err
	}
	h.locked <- tx.Conn().PgConn().PID()
	select {
	case <-h.commit:
		return skipped, nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

func waitForRowLock(t *testing.T, ctx context.Context, pool *pgxpool.Pool, blocker uint32) {
	t.Helper()
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		var blocked bool
		require.NoError(c, pool.QueryRow(ctx, `
			select exists (
				select from pg_stat_activity
				where datname = current_database() and $1::int = any(pg_blocking_pids(pid))
			)`, int64(blocker)).Scan(&blocked))
		require.True(c, blocked, "the second transaction must wait for the first")
	}, 5*time.Second, 10*time.Millisecond)
}
