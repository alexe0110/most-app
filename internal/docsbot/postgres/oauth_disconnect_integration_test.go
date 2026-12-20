//go:build integration

package postgres_test

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	docjobs "github.com/alexe0110/most-app/internal/docsbot/jobs"
	"github.com/alexe0110/most-app/internal/docsbot/postgres"
	"github.com/alexe0110/most-app/internal/platform/db/dbtest"
	pjobs "github.com/alexe0110/most-app/internal/platform/jobs"
	"github.com/alexe0110/most-app/internal/platform/oauth"
)

func TestOAuthStore_disconnectEffects(t *testing.T) {
	pool := dbtest.New(t)
	ctx := t.Context()
	inserter, err := pjobs.NewInserter(pool, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	queue := docjobs.NewQueue(inserter)
	repo := newAdapters(pool, queue)
	repo.OAuthStore = postgres.NewOAuthStore(pool, queue)
	u := makeUser(t, repo, 751)
	user := docsbot.UserID(u.ID.String())
	other := docsbot.UserID(makeUser(t, repo, 752).ID.String())
	require.NoError(t, connectGrant(t, repo, oauth.State{UserID: string(user), Bot: docsbot.BotName, Provider: "google"}, []byte("old-grant")))
	pending := titled(t, repo, user, "pending", "pending")
	backed := titled(t, repo, user, "backed", "backed")
	otherDoc := titled(t, repo, other, "other", "other")
	require.NoError(t, repo.SetBackupStatus(ctx, user, pending.ID, docsbot.BackupPending))
	require.NoError(t, repo.SetBackupStatus(ctx, user, backed.ID, docsbot.BackupBackedUp))
	require.NoError(t, repo.SetBackupStatus(ctx, other, otherDoc.ID, docsbot.BackupPending))
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	_, err = queue.InsertUpload(ctx, tx, user, pending.ID)
	require.NoError(t, err)
	_, err = queue.InsertUpload(ctx, tx, other, otherDoc.ID)
	require.NoError(t, err)
	require.NoError(t, tx.Commit(ctx))
	before := backupOf(t, repo, user, backed.ID)
	grant, err := repo.BeginDisconnect(ctx, string(user), docsbot.BotName, "google")
	require.NoError(t, err)
	_, err = pool.Exec(ctx, "alter table events add constraint reject_disconnect check (name <> 'drive_disconnected')")
	require.NoError(t, err)
	require.Error(t, repo.CompleteDisconnect(ctx, string(user), docsbot.BotName, "google", grant))
	ig, err := repo.Integration(ctx, string(user), docsbot.BotName, "google")
	require.NoError(t, err)
	require.Equal(t, grant, ig)
	require.Equal(t, docsbot.BackupPending, backupOf(t, repo, user, pending.ID).BackupStatus)
	var queued int
	require.NoError(t, pool.QueryRow(ctx, "select count(*) from river_job where kind = 'upload_document' and args->>'UserID' = $1", string(user)).Scan(&queued))
	require.Equal(t, 1, queued)
	_, err = pool.Exec(ctx, "alter table events drop constraint reject_disconnect")
	require.NoError(t, err)
	require.NoError(t, repo.CompleteDisconnect(ctx, string(user), docsbot.BotName, "google", grant))
	require.Equal(t, docsbot.BackupNone, backupOf(t, repo, user, pending.ID).BackupStatus)
	require.Equal(t, docsbot.BackupPending, backupOf(t, repo, other, otherDoc.ID).BackupStatus)
	require.Equal(t, before, backupOf(t, repo, user, backed.ID))
	var count int
	require.NoError(t, pool.QueryRow(ctx, "select count(*) from river_job where kind = 'upload_document' and args->>'UserID' = $1", string(user)).Scan(&count))
	require.Zero(t, count)
	require.NoError(t, pool.QueryRow(ctx, "select count(*) from river_job where kind = 'upload_document' and args->>'UserID' = $1", string(other)).Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, pool.QueryRow(ctx, "select count(*) from events where user_id = $1 and name = 'drive_disconnected'", u.ID).Scan(&count))
	require.Equal(t, 1, count)
}

func TestOAuthStore_disconnectSuperseded(t *testing.T) {
	pool := dbtest.New(t)
	repo := newAdapters(pool, noJobs{})
	ctx := t.Context()
	u := makeUser(t, repo, 753)
	uid := u.ID.String()
	state := oauth.State{UserID: uid, Bot: docsbot.BotName, Provider: "google"}
	require.NoError(t, connectGrant(t, repo, state, []byte("old")))
	old, err := repo.BeginDisconnect(ctx, uid, state.Bot, state.Provider)
	require.NoError(t, err)
	require.NoError(t, repo.DeleteUserData(ctx, docsbot.UserID(uid)))
	require.Equal(t, u.ID, makeUser(t, repo, 753).ID)
	state.Value = "new"
	fresh := claimGrant(t, repo, state)
	require.ErrorIs(t, repo.CompleteDisconnect(ctx, uid, state.Bot, state.Provider, old), oauth.ErrDisconnectSuperseded)
	_, err = repo.Finalize(ctx, fresh, oauth.Grant{RefreshTokenEnc: []byte("fresh grant"), AccountKey: "test-account"})
	require.NoError(t, err)
	require.ErrorIs(t, repo.CompleteDisconnect(ctx, uid, state.Bot, state.Provider, old), oauth.ErrDisconnectSuperseded)
	ig, err := repo.Integration(ctx, uid, state.Bot, state.Provider)
	require.NoError(t, err)
	require.Equal(t, oauth.StatusActive, ig.Status)
	require.Equal(t, []byte("fresh grant"), ig.RefreshTokenEnc)
	var count int
	require.NoError(t, pool.QueryRow(ctx, "select count(*) from events where user_id = $1 and name = 'drive_disconnected'", u.ID).Scan(&count))
	require.Zero(t, count)
}

func TestOAuthStore_userLockAllowsForeignKeyShare(t *testing.T) {
	pool := dbtest.New(t)
	repo := newAdapters(pool, noJobs{})
	u := makeUser(t, repo, 754)
	ctx := t.Context()
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(ctx) }() // no-op if the transaction was already closed
	var locked string
	require.NoError(t, tx.QueryRow(ctx, "select id::text from users where id = $1 for key share", u.ID).Scan(&locked))
	lockCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	active, err := repo.q.LockUserActive(lockCtx, u.ID)
	require.NoError(t, err, "OAuth lock must be compatible with a grouped upload's FK key-share lock")
	require.True(t, active)
}
