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
			queued, err := e.with(m).SetTitle(ctx, e.user, titleDoc, "Новое", docsbot.ProviderGoogle)
			require.NoError(t, err)
			require.False(t, queued)
			r := e.row(t, titleDoc)
			require.Equal(t, "Новое", r.Title)
			require.Equal(t, tt.sync, r.Sync)
			require.Equal(t, 1, r.Meta)

			catDoc := e.seed(t, e.user, "c", "backed_up", tt.sync)
			e.moveTo(t, catDoc, "yandex")
			queued, err = e.with(m).SetCategory(ctx, e.user, catDoc, docsbot.CatPassport, docsbot.ProviderGoogle)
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
				docsbot.IncomingFile{Kind: docsbot.KindDocument, FileID: "n", FileUniqueID: "n-u"}, tt.cloud)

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
			m := &marker{pool: e.pool}

			got, err := e.with(m).DeleteDocument(t.Context(), e.user, id, tt.cloud)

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

func TestSyncs_setRemoteIDOnlyOnTheSameProvider(t *testing.T) {
	tests := []struct {
		name         string
		backup       string
		provider     string // overrides the seeded backup_provider when set
		wantRemote   string
		wantProvider string
	}{
		{name: "same provider is updated", backup: "backed_up", wantRemote: "remote-new", wantProvider: "google"},
		{name: "another provider is left", backup: "backed_up", provider: "yandex", wantRemote: "remote-a", wantProvider: "yandex"},
		{name: "no provider is left", backup: "none"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSyncEnv(t)
			ctx := t.Context()
			id := e.seed(t, e.user, "a", tt.backup, "ok")
			if tt.provider != "" {
				_, err := e.pool.Exec(ctx, `update documents set backup_provider = $2 where id = $1::uuid`, string(id), tt.provider)
				require.NoError(t, err)
			}
			_, err := e.with(&marker{pool: e.pool}).SetTitle(ctx, e.user, id, "Новое", docsbot.ProviderGoogle)
			require.NoError(t, err)
			before := e.row(t, id)

			require.NoError(t, e.repo.SetRemoteID(ctx, e.user, id, docsbot.ProviderGoogle, "remote-new"))

			r := e.row(t, id)
			require.Equal(t, tt.wantRemote, r.Remote)
			require.Equal(t, tt.wantProvider, r.Provider)
			require.Equal(t, before.Meta, r.Meta, "meta_version is not checked nor bumped")
			require.Equal(t, before.Sync, r.Sync)
		})
	}
}
