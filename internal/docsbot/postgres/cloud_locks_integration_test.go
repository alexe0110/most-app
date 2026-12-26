//go:build integration

package postgres_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/postgres"
)

func TestCloudLocks_independentSessionsAndLoss(t *testing.T) {
	e := newSyncEnv(t)
	a := postgres.NewCloudLocks(e.pool)
	b := postgres.NewCloudLocks(e.pool)

	ctx, release, err := a.Acquire(t.Context(), "document:owner:one")
	require.NoError(t, err)
	defer release()
	_, _, err = b.Acquire(t.Context(), "document:owner:one")
	require.ErrorIs(t, err, docsbot.ErrCloudBusy)

	_, releaseOther, err := b.Acquire(t.Context(), "document:other:two")
	require.NoError(t, err)
	releaseOther()

	// The session disappears even though the worker itself has not returned.
	// No transaction is open while the lock is held.
	var terminated bool
	require.NoError(t, e.pool.QueryRow(t.Context(), `select pg_terminate_backend(pid) from pg_locks
		where locktype = 'advisory' and granted and database = (select oid from pg_database where datname = current_database())`).Scan(&terminated))
	require.True(t, terminated)
	require.Eventually(t, func() bool { return ctx.Err() != nil }, 5*time.Second, 20*time.Millisecond)

	_, releaseNew, err := b.Acquire(t.Context(), "document:owner:one")
	require.NoError(t, err)
	releaseNew()
}

func TestRemoteSync_claimAndCompleteNewerEdit(t *testing.T) {
	e := newSyncEnv(t)
	id := e.seed(t, e.user, "owned", "backed_up", "pending")
	m := &marker{pool: e.pool}
	first, second := e.with(m), e.with(m)
	ctx, release, err := first.LockCloudWork(t.Context(), e.user, id)
	require.NoError(t, err)
	defer release()
	_, _, err = second.LockCloudWork(t.Context(), e.user, id)
	require.ErrorIs(t, err, docsbot.ErrCloudBusy)

	doc, err := first.DocumentByID(ctx, e.user, id)
	require.NoError(t, err)
	won, err := first.ClaimRemoteSync(ctx, e.user, doc)
	require.NoError(t, err)
	require.True(t, won)

	queued, err := second.SetTitle(t.Context(), e.user, id, "latest", active(docsbot.ProviderGoogle))
	require.NoError(t, err)
	require.True(t, queued)
	cur, err := first.CompleteRemoteSync(ctx, e.user, doc, docsbot.RemoteSyncOutcome{RemoteID: "moved", Status: docsbot.SyncOK})
	require.NoError(t, err)
	require.Equal(t, docsbot.SyncPending, cur.SyncStatus)
	require.Equal(t, "moved", cur.RemoteID)
	require.Equal(t, "latest", cur.Title)
	require.Equal(t, 2, m.calls)
	_, err = first.CompleteRemoteSync(ctx, e.user, doc, docsbot.RemoteSyncOutcome{RemoteID: "late", Status: docsbot.SyncOK})
	require.ErrorIs(t, err, docsbot.ErrNotFound)
	require.Equal(t, "moved", e.row(t, id).Remote)
}

func TestRemoteSync_busyCompletionDoesNotEnqueueDuplicate(t *testing.T) {
	e := newSyncEnv(t)
	id := e.seed(t, e.user, "owned", "backed_up", "pending")
	m := &marker{pool: e.pool}
	repo := e.with(m)
	ctx, release, err := repo.LockCloudWork(t.Context(), e.user, id)
	require.NoError(t, err)
	defer release()
	doc, err := repo.DocumentByID(ctx, e.user, id)
	require.NoError(t, err)
	won, err := repo.ClaimRemoteSync(ctx, e.user, doc)
	require.NoError(t, err)
	require.True(t, won)
	current, err := repo.CompleteRemoteSync(ctx, e.user, doc, docsbot.RemoteSyncOutcome{RemoteID: doc.RemoteID, Status: docsbot.SyncPending})
	require.NoError(t, err)
	require.Equal(t, docsbot.SyncPending, current.SyncStatus)
	require.Zero(t, m.calls, "the original River job will retry")
}

func TestCloudLocks_ownerSlotsHeldUntilTheSessionCloses(t *testing.T) {
	e := newSyncEnv(t)
	locks := postgres.NewCloudLocks(e.pool)
	const user = docsbot.UserID("u")

	firstCtx, releaseFirst, err := locks.Acquire(t.Context(), "document:u:1")
	require.NoError(t, err)
	won, err := locks.TryOwnerSlot(firstCtx, user, 2)
	require.NoError(t, err)
	require.True(t, won)

	secondCtx, releaseSecond, err := locks.Acquire(t.Context(), "document:u:2")
	require.NoError(t, err)
	won, err = locks.TryOwnerSlot(secondCtx, user, 2)
	require.NoError(t, err)
	require.True(t, won, "the owner's second slot")
	won, err = locks.TryOwnerSlot(secondCtx, "other", 1)
	require.NoError(t, err)
	require.True(t, won, "other owners have their own slots")

	thirdCtx, releaseThird, err := locks.Acquire(t.Context(), "document:u:3")
	require.NoError(t, err)
	defer releaseThird()
	won, err = locks.TryOwnerSlot(thirdCtx, user, 2)
	require.NoError(t, err)
	require.False(t, won, "both slots are held")

	releaseFirst()
	// Closing a connection does not wait for its backend to exit, and only the exit
	// frees the session's locks.
	require.Eventually(t, func() bool {
		won, err := locks.TryOwnerSlot(thirdCtx, user, 2)
		return err == nil && won
	}, 5*time.Second, 10*time.Millisecond, "closing the session frees its slot")
	releaseSecond()

	_, err = locks.TryOwnerSlot(t.Context(), user, 1)
	require.Error(t, err, "a slot needs the document lock's session")
}
