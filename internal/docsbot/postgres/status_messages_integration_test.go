//go:build integration

package postgres_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/postgres"
	"github.com/alexe0110/most-app/internal/platform/db/dbtest"
)

func newDoc(t *testing.T, repo *adapters, u postgres.User, uniq string) docsbot.DocumentID {
	t.Helper()
	d, err := repo.q.InsertDocument(t.Context(), postgres.InsertDocumentParams{
		UserID: u.ID, Status: "saved", Kind: "document", Category: "passport",
		Title: "t-" + uniq, TgFileID: "f-" + uniq, TgFileUniqueID: uniq,
	})
	require.NoError(t, err)
	return docsbot.DocumentID(d.ID.String())
}

func TestStatusMessages_notificationTimesAreShared(t *testing.T) {
	pool := dbtest.New(t)
	repo := newAdapters(pool, noJobs{})
	user := docsbot.UserID(makeUser(t, repo, 801).ID.String())
	ctx := t.Context()
	require.NoError(t, repo.SetInlineEnabled(ctx, user, false))
	other := postgres.NewStatusMessages(pool)
	sm, err := repo.Create(ctx, user, 801, 12, docsbot.StatusSingle)
	require.NoError(t, err)
	require.Zero(t, sm.LastEditAt)
	last, err := other.LastReconnectPrompt(ctx, user)
	require.NoError(t, err)
	require.Zero(t, last)

	require.NoError(t, repo.MarkStatusEdit(ctx, user, sm.ID))
	require.NoError(t, repo.MarkReconnectPrompt(ctx, user))
	got, err := other.ByID(ctx, user, sm.ID)
	require.NoError(t, err)
	require.WithinDuration(t, time.Now(), got.LastEditAt, time.Minute)
	last, err = other.LastReconnectPrompt(ctx, user)
	require.NoError(t, err)
	require.WithinDuration(t, time.Now(), last, time.Minute)
}

func TestStatusMessages_lifecycle(t *testing.T) {
	repo := newRepo(t)
	ctx := t.Context()
	u := makeUser(t, repo, 800)
	user := docsbot.UserID(u.ID.String())

	_, ok, err := repo.OpenForUser(ctx, user)
	require.NoError(t, err)
	require.False(t, ok, "no status message yet")

	sm, err := repo.Create(ctx, user, 800, 11, docsbot.StatusSingle)
	require.NoError(t, err)
	require.NotEmpty(t, sm.ID)
	require.Equal(t, 11, sm.MessageID)
	require.Equal(t, docsbot.StatusSingle, sm.Kind)
	require.EqualValues(t, 800, sm.ChatID)
	require.False(t, sm.Closed)
	require.WithinDuration(t, time.Now(), sm.CreatedAt, time.Minute)

	got, ok, err := repo.OpenForUser(ctx, user)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, sm.ID, got.ID)

	byID, err := repo.ByID(ctx, user, sm.ID)
	require.NoError(t, err)
	require.Equal(t, user, byID.UserID)
	require.Equal(t, docsbot.StatusSingle, byID.Kind, "kind round-trips")

	// Attach: the document shows up, oldest first.
	d1 := newDoc(t, repo, u, "s1")
	d2 := newDoc(t, repo, u, "s2")
	require.NoError(t, repo.Attach(ctx, user, d1, sm.ID))
	require.NoError(t, repo.Attach(ctx, user, d2, sm.ID))
	require.NoError(t, repo.Attach(ctx, user, d2, sm.ID), "re-attach is idempotent")
	docs, err := repo.DocumentsIn(ctx, user, sm.ID)
	require.NoError(t, err)
	require.Len(t, docs, 2)
	require.Equal(t, d1, docs[0].ID)
	require.Equal(t, d2, docs[1].ID)
	require.Equal(t, sm.ID, docs[0].StatusMessageID)

	// SetMessageID.
	require.NoError(t, repo.SetMessageID(ctx, user, sm.ID, 22))
	byID, err = repo.ByID(ctx, user, sm.ID)
	require.NoError(t, err)
	require.Equal(t, 22, byID.MessageID)

	// Close: no longer offered for grouping, still loadable by id.
	require.NoError(t, repo.Close(ctx, user, sm.ID))
	_, ok, err = repo.OpenForUser(ctx, user)
	require.NoError(t, err)
	require.False(t, ok)
	byID, err = repo.ByID(ctx, user, sm.ID)
	require.NoError(t, err)
	require.True(t, byID.Closed)
	docs, err = repo.DocumentsIn(ctx, user, sm.ID)
	require.NoError(t, err)
	require.Len(t, docs, 2, "documents stay linked after close")
}

func TestStatusMessages_openIsNewestAndPerUser(t *testing.T) {
	repo := newRepo(t)
	ctx := t.Context()
	u := makeUser(t, repo, 810)
	other := makeUser(t, repo, 811)
	user, otherID := docsbot.UserID(u.ID.String()), docsbot.UserID(other.ID.String())

	older, err := repo.Create(ctx, user, 810, 1, docsbot.StatusBatch)
	require.NoError(t, err)
	time.Sleep(5 * time.Millisecond) // created_at is now(); keep the order unambiguous
	newer, err := repo.Create(ctx, user, 810, 2, docsbot.StatusBatch)
	require.NoError(t, err)
	foreign, err := repo.Create(ctx, otherID, 811, 3, docsbot.StatusBatch)
	require.NoError(t, err)

	got, ok, err := repo.OpenForUser(ctx, user)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, newer.ID, got.ID, "newest open message wins")

	require.NoError(t, repo.Close(ctx, user, newer.ID))
	got, ok, err = repo.OpenForUser(ctx, user)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, older.ID, got.ID, "closed message is skipped")

	got, ok, err = repo.OpenForUser(ctx, otherID)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, foreign.ID, got.ID, "other user's message is not mixed in")
}

func TestStatusMessages_notFoundAndBadIDs(t *testing.T) {
	repo := newRepo(t)
	ctx := t.Context()
	user := docsbot.UserID(makeUser(t, repo, 815).ID.String())

	_, err := repo.ByID(ctx, user, "00000000-0000-7000-8000-000000000000")
	require.ErrorIs(t, err, docsbot.ErrNotFound)

	_, err = repo.ByID(ctx, user, "not-a-uuid")
	require.Error(t, err)
	_, _, err = repo.OpenForUser(ctx, "not-a-uuid")
	require.Error(t, err)
}

func TestStatusMessages_deleteUserData(t *testing.T) {
	repo := newRepo(t)
	ctx := t.Context()
	u := makeUser(t, repo, 820)
	other := makeUser(t, repo, 821)
	user, otherID := docsbot.UserID(u.ID.String()), docsbot.UserID(other.ID.String())

	sm, err := repo.Create(ctx, user, 820, 1, docsbot.StatusBatch)
	require.NoError(t, err)
	require.NoError(t, repo.Attach(ctx, user, newDoc(t, repo, u, "x1"), sm.ID))
	keep, err := repo.Create(ctx, otherID, 821, 1, docsbot.StatusBatch)
	require.NoError(t, err)
	require.NoError(t, repo.Attach(ctx, otherID, newDoc(t, repo, other, "x2"), keep.ID))

	require.NoError(t, repo.DeleteUserData(ctx, user), "documents referencing the status message do not block deletion")

	_, err = repo.ByID(ctx, user, sm.ID)
	require.ErrorIs(t, err, docsbot.ErrNotFound, "status messages deleted")
	_, ok, err := repo.OpenForUser(ctx, user)
	require.NoError(t, err)
	require.False(t, ok)

	// The other user's batch is intact.
	docs, err := repo.DocumentsIn(ctx, otherID, keep.ID)
	require.NoError(t, err)
	require.Len(t, docs, 1)
}

func TestStatusMessages_purgeClosedKeepsOpenAndRecent(t *testing.T) {
	pool := dbtest.New(t)
	repo := newAdapters(pool, noJobs{})
	ctx := t.Context()
	u := makeUser(t, repo, 830)
	other := makeUser(t, repo, 831)
	user, otherID := docsbot.UserID(u.ID.String()), docsbot.UserID(other.ID.String())

	closedAt := func(sm docsbot.StatusMessage, age string) {
		t.Helper()
		_, err := pool.Exec(ctx, `update status_messages set closed_at = now() - $2::interval where id = $1::uuid`, string(sm.ID), age)
		require.NoError(t, err)
	}
	newClosed := func(owner docsbot.UserID, msgID int, age string) docsbot.StatusMessage {
		t.Helper()
		sm, err := repo.Create(ctx, owner, 830, msgID, docsbot.StatusBatch)
		require.NoError(t, err)
		require.NoError(t, repo.Close(ctx, owner, sm.ID))
		closedAt(sm, age)
		return sm
	}
	old := newClosed(user, 1, "30 hours")
	oldOther := newClosed(otherID, 2, "48 hours")
	recent := newClosed(user, 3, "1 hour")
	open, err := repo.Create(ctx, user, 830, 4, docsbot.StatusBatch)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `update status_messages set created_at = now() - interval '72 hours' where id = $1::uuid`, string(open.ID))
	require.NoError(t, err)
	attached := newDoc(t, repo, u, "p1")
	kept := newDoc(t, repo, u, "p2")
	require.NoError(t, repo.Attach(ctx, user, attached, old.ID))
	require.NoError(t, repo.Attach(ctx, user, kept, recent.ID))
	// A failed upload keeps its message: the «Повторить» button on it still needs the row.
	withFailed := newClosed(user, 5, "30 hours")
	failed := newDoc(t, repo, u, "p3")
	require.NoError(t, repo.Attach(ctx, user, failed, withFailed.ID))
	require.NoError(t, repo.SetBackupStatus(ctx, user, failed, docsbot.BackupFailed))
	uncertain := newClosed(user, 8, "30 hours")
	unconfirmed := newDoc(t, repo, u, "p4")
	require.NoError(t, repo.Attach(ctx, user, unconfirmed, uncertain.ID))
	require.NoError(t, repo.FailBackup(ctx, user, unconfirmed, docsbot.BackupReasonUncertain))
	for i, reason := range []docsbot.BackupReason{docsbot.BackupReasonManual, docsbot.BackupReasonIndependent} {
		sm := newClosed(user, 6+i, "30 hours")
		id := newDoc(t, repo, u, string(reason))
		require.NoError(t, repo.Attach(ctx, user, id, sm.ID))
		require.NoError(t, repo.FailBackup(ctx, user, id, reason))
	}

	n, err := repo.PurgeClosed(ctx, time.Now().Add(-24*time.Hour))

	require.NoError(t, err)
	require.Equal(t, 4, n, "only the retryable failed uploads keep their old messages")
	_, err = repo.ByID(ctx, user, old.ID)
	require.ErrorIs(t, err, docsbot.ErrNotFound)
	_, err = repo.ByID(ctx, otherID, oldOther.ID)
	require.ErrorIs(t, err, docsbot.ErrNotFound)
	_, err = repo.ByID(ctx, user, recent.ID)
	require.NoError(t, err, "closed recently: kept")
	_, err = repo.ByID(ctx, user, open.ID)
	require.NoError(t, err, "open stays however old")
	_, err = repo.ByID(ctx, user, withFailed.ID)
	require.NoError(t, err, "closed long ago but a document in it failed to upload: kept")
	_, err = repo.ByID(ctx, user, uncertain.ID)
	require.NoError(t, err, "a Google upload without a confirmed result is repeated from there too")

	got, err := repo.DocumentByID(ctx, user, attached)
	require.NoError(t, err, "documents outlive their status message")
	require.Empty(t, got.StatusMessageID, "and are detached from it")
	got, err = repo.DocumentByID(ctx, user, kept)
	require.NoError(t, err)
	require.Equal(t, recent.ID, got.StatusMessageID)

	n, err = repo.PurgeClosed(ctx, time.Now().Add(-24*time.Hour))
	require.NoError(t, err)
	require.Zero(t, n, "nothing left to purge")
}
