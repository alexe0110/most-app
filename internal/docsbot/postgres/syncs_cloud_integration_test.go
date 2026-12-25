//go:build integration

package postgres_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// moveTo puts a backed-up document's file in another cloud; "" leaves it in Google.
func (e syncEnv) moveTo(t *testing.T, id docsbot.DocumentID, provider docsbot.Provider) {
	t.Helper()
	if provider == "" {
		return
	}
	_, err := e.pool.Exec(t.Context(), `update documents set backup_provider = $2 where id = $1::uuid and remote_id is not null`, string(id), string(provider))
	require.NoError(t, err)
}

// A file in another cloud than the active one is never synced: a rename or a
// new category changes only the row, and a stale pending stays as it is.
func TestSyncs_editsOutsideTheActiveCloudChangeOnlyTheRow(t *testing.T) {
	tests := []struct {
		name string
		sync string
	}{
		{"backed up to another cloud", "ok"},
		{"another cloud keeps a stale pending", "pending"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSyncEnv(t)
			ctx := t.Context()
			m := &marker{pool: e.pool}

			titleDoc := e.seed(t, e.user, "t", "backed_up", tt.sync)
			e.moveTo(t, titleDoc, "yandex")
			queued, err := e.with(m).SetTitle(ctx, e.user, titleDoc, "Новое", active(docsbot.ProviderGoogle))
			require.NoError(t, err)
			require.False(t, queued)
			r := e.row(t, titleDoc)
			require.Equal(t, "Новое", r.Title)
			require.Equal(t, tt.sync, r.Sync)
			require.Equal(t, 1, r.Meta)

			catDoc := e.seed(t, e.user, "c", "backed_up", tt.sync)
			e.moveTo(t, catDoc, "yandex")
			queued, err = e.with(m).SetCategory(ctx, e.user, catDoc, docsbot.CatPassport, active(docsbot.ProviderGoogle))
			require.NoError(t, err)
			require.False(t, queued)
			r = e.row(t, catDoc)
			require.Equal(t, string(docsbot.CatPassport), r.Category)
			require.Equal(t, tt.sync, r.Sync)
			require.Equal(t, 1, r.Meta)
			require.Zero(t, m.calls, "no sync job")
		})
	}
}

func TestSyncs_replaceContentOutsideTheActiveCloudChangesOnlyTheRow(t *testing.T) {
	tests := []struct {
		name     string
		cloud    docsbot.Provider
		provider docsbot.Provider // the file's cloud when not Google
	}{
		{"no active cloud", "", ""},
		{"file in another cloud", docsbot.ProviderGoogle, "yandex"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSyncEnv(t)
			id := e.seed(t, e.user, "a", "backed_up", "ok")
			e.moveTo(t, id, tt.provider)
			m := &marker{pool: e.pool}

			replaced, err := e.with(m).ReplaceContent(t.Context(), e.user, id,
				docsbot.IncomingFile{Kind: docsbot.KindDocument, FileID: "n", FileUniqueID: "n-u"}, active(tt.cloud))

			require.NoError(t, err)
			require.True(t, replaced)
			got := e.row(t, id)
			require.Equal(t, "n", got.TgFile)
			require.Equal(t, "ok", got.Sync)
			require.False(t, got.Dirty)
			require.Zero(t, m.calls)
		})
	}
}

// Deleting a file's row trashes the file only in the active cloud, and in the
// cloud the row names; a file in another cloud stays and the caller is told.
func TestSyncs_deleteInAnotherCloud(t *testing.T) {
	tests := []struct {
		name       string
		cloud      docsbot.Provider // the active cloud
		want       docsbot.Deleted
		wantInsert int
	}{
		{"yandex active: trashed there", "yandex", docsbot.Deleted{}, 1},
		{"google active: file kept", docsbot.ProviderGoogle, docsbot.Deleted{RemoteKept: true, Provider: "yandex"}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSyncEnv(t)
			id := e.seed(t, e.user, "a", "backed_up", "ok")
			e.moveTo(t, id, "yandex")
			e.bindTo(t, id, "account-a")
			m := &marker{pool: e.pool}
			cloud := docsbot.Binding{Provider: tt.cloud, Active: true, Account: "account-a"}

			got, err := e.with(m).DeleteDocument(t.Context(), e.user, id, cloud)

			require.NoError(t, err)
			require.Equal(t, tt.want, got, "a kept file names the row's cloud")
			require.False(t, e.exists(t, id))
			require.Equal(t, tt.wantInsert, m.calls)
			if tt.wantInsert == 1 {
				require.Equal(t, "remote-a", m.remote)
				require.Equal(t, docsbot.Provider("yandex"), m.provider, "the cloud comes from the row")
			}
		})
	}
}

func TestSyncs_completeOnlyOnClaimedCopy(t *testing.T) {
	e := newSyncEnv(t)
	ctx := t.Context()
	id := e.seed(t, e.user, "a", "backed_up", "pending")
	doc := backupOf(t, e.repo, e.user, id)
	won, err := e.repo.ClaimRemoteSync(ctx, e.user, doc)
	require.NoError(t, err)
	require.True(t, won)
	_, err = e.pool.Exec(ctx, `update documents set backup_provider = 'yandex' where id = $1::uuid`, string(id))
	require.NoError(t, err)
	_, err = e.repo.CompleteRemoteSync(ctx, e.user, doc, docsbot.RemoteSyncOutcome{RemoteID: "remote-new", Status: docsbot.SyncOK})
	require.ErrorIs(t, err, docsbot.ErrNotFound)
	require.Equal(t, "remote-a", e.row(t, id).Remote)
	require.Equal(t, "yandex", e.row(t, id).Provider)
}

// connect stores the user's connection to provider with account ("" unknown) at
// generation, as OAuthStore does on a consent.
func (e syncEnv) connect(t *testing.T, provider, account string, generation int64) {
	t.Helper()
	_, err := e.pool.Exec(t.Context(),
		`insert into integrations (user_id, bot, provider, status, account_key, generation)
		 values ($1::uuid, 'docs', $2, 'active', nullif($3, ''), $4)
		 on conflict (user_id, bot, provider) do update set account_key = excluded.account_key, generation = excluded.generation`,
		string(e.user), provider, account, generation)
	require.NoError(t, err)
}

// bindTo records the account that holds a document's copy; "" leaves it unverified.
func (e syncEnv) bindTo(t *testing.T, id docsbot.DocumentID, account string) {
	t.Helper()
	_, err := e.pool.Exec(t.Context(), `update documents set backup_account = nullif($2, '') where id = $1::uuid`, string(id), account)
	require.NoError(t, err)
}

// account is the account stored with a document's copy, "" for none.
func (e syncEnv) account(t *testing.T, id docsbot.DocumentID) string {
	t.Helper()
	var account *string
	require.NoError(t, e.pool.QueryRow(t.Context(), `select backup_account from documents where id = $1::uuid`, string(id)).Scan(&account))
	if account == nil {
		return ""
	}
	return *account
}

// An edit follows the copy only when the binding acts on it: the connection's
// own account, or an account not known on either side. Another account's copy
// changes only in the row, and its deletion keeps the file.
func TestSyncs_editsInAnotherAccountChangeOnlyTheRow(t *testing.T) {
	tests := []struct {
		name, copy, binding string
		acts                bool
	}{
		{"the connection's own", "a", "a", true},
		{"another account", "b", "a", false},
		{"unverified copy", "", "a", true},
		{"unknown connection", "b", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSyncEnv(t)
			ctx := t.Context()
			cloud := docsbot.Binding{Provider: docsbot.ProviderGoogle, Active: true, Account: docsbot.AccountKey(tt.binding)}
			seed := func(unique string) docsbot.DocumentID {
				id := e.seed(t, e.user, unique, "backed_up", "ok")
				e.bindTo(t, id, tt.copy)
				return id
			}
			m := &marker{pool: e.pool}

			queued, err := e.with(m).SetTitle(ctx, e.user, seed("t"), "Новое", cloud)
			require.NoError(t, err)
			require.Equal(t, tt.acts, queued, "rename")
			queued, err = e.with(m).SetCategory(ctx, e.user, seed("c"), docsbot.CatPassport, cloud)
			require.NoError(t, err)
			require.Equal(t, tt.acts, queued, "recategorize")
			replacedID := seed("r")
			_, err = e.with(m).ReplaceContent(ctx, e.user, replacedID, docsbot.IncomingFile{Kind: docsbot.KindDocument, FileID: "n", FileUniqueID: "n-u"}, cloud)
			require.NoError(t, err)
			require.Equal(t, tt.acts, e.row(t, replacedID).Dirty, "replace")
			jobs := m.calls

			deleted, err := e.with(m).DeleteDocument(ctx, e.user, seed("d"), cloud)
			require.NoError(t, err)
			if tt.acts {
				require.Equal(t, docsbot.Deleted{}, deleted)
				require.Equal(t, jobs+1, m.calls, "trash queued")
				require.Equal(t, docsbot.AccountKey(tt.copy), m.account, "the trash job carries the copy's account")
				return
			}
			require.Equal(t, docsbot.Deleted{RemoteKept: true, Provider: docsbot.ProviderGoogle, OtherAccount: true}, deleted)
			require.Zero(t, m.calls, "no job for another account's copy")
		})
	}
}

// Work started under one consent never records its outcome under a newer one:
// MarkBackedUp, BindCopy and a sync transition apply only while the
// connection is at the generation the job read.
func TestSyncs_generationFence(t *testing.T) {
	const current, stale = 2, 1
	tests := []struct {
		name        string
		generation  int64
		run         func(t *testing.T, e syncEnv, id docsbot.DocumentID, gen int64) (bool, error)
		wantApplied bool
		wantErr     error
		wantAccount string
	}{
		{"backed up under the current consent takes its account", current, markBackedUp, true, nil, "k1"},
		{"backed up under a stale consent records nothing", stale, markBackedUp, false, docsbot.ErrBindingChanged, ""},
		{"a copy bound under the current consent", current, bindCopy, true, nil, "owner"},
		{"a copy bound under a stale consent stays unverified", stale, bindCopy, false, nil, ""},
		{"missing under the current consent", current, transitionMissing, true, nil, ""},
		{"missing under a stale consent is not recorded", stale, transitionMissing, false, nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSyncEnv(t)
			e.connect(t, "google", "k1", current)
			id := e.seed(t, e.user, "a", "backed_up", "ok")

			applied, err := tt.run(t, e, id, tt.generation)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tt.wantApplied, applied)
			require.Equal(t, tt.wantAccount, e.account(t, id))
		})
	}
}

// markBackedUp records a new upload "remote-new" of a pending document.
func markBackedUp(t *testing.T, e syncEnv, id docsbot.DocumentID, gen int64) (bool, error) {
	t.Helper()
	_, err := e.pool.Exec(t.Context(), `update documents set backup_status = 'uploading', remote_id = null, backup_provider = null where id = $1::uuid`, string(id))
	require.NoError(t, err)
	m := &marker{pool: e.pool}
	_, err = e.with(m).MarkBackedUp(t.Context(), e.user, id, docsbot.BackedUp{
		Provider: docsbot.ProviderGoogle, RemoteID: "remote-new", NeedsPlacement: true, Generation: gen,
	})
	r := e.row(t, id)
	if err != nil {
		require.Equal(t, "uploading", r.Backup, "rolled back")
		require.Empty(t, r.Remote)
		require.Zero(t, m.calls, "no sync job")
	}
	return r.Backup == "backed_up", err
}

func bindCopy(t *testing.T, e syncEnv, id docsbot.DocumentID, gen int64) (bool, error) {
	t.Helper()
	b := docsbot.CopyBinding{Provider: docsbot.ProviderGoogle, RemoteID: "remote-a", Account: "owner", Generation: gen}
	bound, err := e.repo.BindCopy(t.Context(), e.user, id, b)
	if bound {
		again, err := e.repo.BindCopy(t.Context(), e.user, id, docsbot.CopyBinding{Provider: b.Provider, RemoteID: b.RemoteID, Account: "other", Generation: gen})
		require.NoError(t, err)
		require.False(t, again, "a bound copy is not bound again")
		other, err := e.repo.BindCopy(t.Context(), e.user, id, docsbot.CopyBinding{Provider: b.Provider, RemoteID: "remote-x", Account: "other", Generation: gen})
		require.NoError(t, err)
		require.False(t, other, "another copy is not this one")
	}
	return bound, err
}

func transitionMissing(t *testing.T, e syncEnv, id docsbot.DocumentID, gen int64) (bool, error) {
	t.Helper()
	moved, err := e.repo.TransitionSyncStatus(t.Context(), e.user, id, docsbot.SyncTransition{
		RemoteID: "remote-a", MetaVersion: 0, From: docsbot.SyncOK, To: docsbot.SyncMissing, Generation: gen,
	})
	want := "ok"
	if moved {
		want = "missing"
	}
	require.Equal(t, want, e.row(t, id).Sync)
	return moved, err
}

// The account goes with the copy: a retry of a missing copy drops both, and an
// account an old binary left behind without its copy reads as none.
func TestSyncs_accountGoesWithTheCopy(t *testing.T) {
	e := newSyncEnv(t)
	ctx := t.Context()
	missing := e.seed(t, e.user, "m", "backed_up", "missing")
	e.bindTo(t, missing, "k")

	queued, err := e.with(&marker{pool: e.pool}).RetryUpload(ctx, e.user, missing, docsbot.CardMessage{})

	require.NoError(t, err)
	require.True(t, queued)
	require.Empty(t, e.row(t, missing).Remote)
	require.Empty(t, e.account(t, missing), "the fresh upload may go to another account")

	leftover := e.seed(t, e.user, "l", "failed", "ok")
	e.bindTo(t, leftover, "k")
	doc, err := e.repo.DocumentByID(ctx, e.user, leftover)
	require.NoError(t, err)
	require.Empty(t, doc.BackupAccount, "an account without a copy means nothing")
}

func TestSyncs_staleCompletionAndSweeperCannotWrite(t *testing.T) {
	e := newSyncEnv(t)
	ctx := t.Context()
	e.connect(t, "google", "b", 2)
	_, err := e.pool.Exec(ctx, "insert into docs_settings (user_id, storage_provider) values ($1::uuid, 'google') on conflict (user_id) do update set storage_provider = 'google'", string(e.user))
	require.NoError(t, err)
	id := e.seed(t, e.user, "a", "backed_up", "pending")
	stale := docsbot.WithBinding(ctx, docsbot.Binding{Provider: docsbot.ProviderGoogle, Active: true, Account: "a", Generation: 1})
	doc := backupOf(t, e.repo, e.user, id)
	won, err := e.repo.ClaimRemoteSync(stale, e.user, doc)
	require.ErrorIs(t, err, docsbot.ErrBindingChanged)
	require.False(t, won)
	_, err = e.repo.CompleteRemoteSync(stale, e.user, doc, docsbot.RemoteSyncOutcome{RemoteID: "new-id", Status: docsbot.SyncOK})
	require.ErrorIs(t, err, docsbot.ErrBindingChanged)
	_, err = e.repo.TransitionSyncStatus(stale, e.user, id, docsbot.SyncTransition{RemoteID: doc.RemoteID, From: docsbot.SyncPending, To: docsbot.SyncFailed})
	require.ErrorIs(t, err, docsbot.ErrBindingChanged)
	require.ErrorIs(t, e.repo.FailBackup(stale, e.user, id, docsbot.BackupReasonUnavailable), docsbot.ErrBindingChanged)
	require.ErrorIs(t, e.repo.RequeueUpload(stale, e.user, id), docsbot.ErrBindingChanged)
	failed := e.seed(t, e.user, "f", "failed", "ok")
	queued, err := e.repo.RetryUpload(stale, e.user, failed, docsbot.CardMessage{})
	require.ErrorIs(t, err, docsbot.ErrBindingChanged)
	require.False(t, queued)
	require.Equal(t, "failed", e.row(t, failed).Backup)
	require.Equal(t, "pending", e.row(t, id).Sync)
	require.Equal(t, "remote-a", e.row(t, id).Remote)
}

// Nothing is claimed for a connection that is not the one the caller checked.
func TestStartGroupedUpload_staleConnectionClaimsNothing(t *testing.T) {
	connections := []struct {
		name       string
		generation int64
		status     string
	}{
		{"stale generation", 2, "active"},
		{"inactive connection", 1, "revoked"},
	}
	for _, claim := range []docsbot.GroupedClaim{docsbot.ClaimNotBackedUp, docsbot.ClaimFailedUploads} {
		for _, tt := range connections {
			t.Run(string(claim)+"/"+tt.name, func(t *testing.T) {
				e := newSyncEnv(t)
				ctx := t.Context()
				e.connect(t, "google", "a", tt.generation)
				_, err := e.pool.Exec(ctx, "update integrations set status = $2 where user_id = $1::uuid", string(e.user), tt.status)
				require.NoError(t, err)
				_, err = e.pool.Exec(ctx, "insert into docs_settings (user_id, storage_provider) values ($1::uuid, 'google') on conflict (user_id) do update set storage_provider = 'google'", string(e.user))
				require.NoError(t, err)
				ids := []docsbot.DocumentID{e.seed(t, e.user, "f", "failed", "ok"), e.seed(t, e.user, "n", "none", "ok")}
				before := []docsbot.Document{backupOf(t, e.repo, e.user, ids[0]), backupOf(t, e.repo, e.user, ids[1])}
				checked := docsbot.WithBinding(ctx, docsbot.Binding{Provider: docsbot.ProviderGoogle, Active: true, Account: "a", Generation: 1})
				m := &marker{pool: e.pool}

				id, ok, err := e.with(m).StartGroupedUpload(checked, docsbot.GroupedUpload{User: e.user, ChatID: 1, MessageID: 2, Claim: claim})

				require.ErrorIs(t, err, docsbot.ErrBindingChanged)
				require.False(t, ok)
				require.Empty(t, id)
				for i, doc := range before {
					require.Equal(t, doc, backupOf(t, e.repo, e.user, ids[i]))
				}
				require.Zero(t, statusMessageCount(t, e.pool))
				require.Zero(t, m.calls)
			})
		}
	}
}
