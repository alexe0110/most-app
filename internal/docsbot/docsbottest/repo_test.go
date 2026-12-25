package docsbottest_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
)

// The fake keeps backup_provider in step with remote_id like the check
// constraint does, so SetRemoteID's provider guard behaves as in Postgres.
func TestFakeRepo_providerFollowsRemoteID(t *testing.T) {
	const user = docsbot.UserID("u1")
	tests := []struct {
		name         string
		doc          docsbot.Document
		act          func(*docsbottest.FakeRepo, docsbot.DocumentID)
		wantProvider docsbot.Provider
		wantRemote   string
	}{
		{
			name:         "seeded remote id gets Google",
			doc:          docsbot.Document{UserID: user, RemoteID: "r1", BackupStatus: docsbot.BackupBackedUp},
			wantProvider: docsbot.ProviderGoogle, wantRemote: "r1",
		},
		{
			name: "seeded without remote id has no provider",
			doc:  docsbot.Document{UserID: user},
		},
		{
			name: "claiming a missing file clears both",
			doc: docsbot.Document{
				UserID: user, RemoteID: "r1", BackupStatus: docsbot.BackupBackedUp, SyncStatus: docsbot.SyncMissing,
			},
			act: func(r *docsbottest.FakeRepo, id docsbot.DocumentID) {
				ok, err := (&docsbottest.FakeUploads{Repo: r}).RetryUpload(t.Context(), user, id, docsbot.CardMessage{})
				require.NoError(t, err)
				require.True(t, ok)
			},
		},
		{
			name: "marking backed up records the provider",
			doc:  docsbot.Document{UserID: user, BackupStatus: docsbot.BackupPending},
			act: func(r *docsbottest.FakeRepo, id docsbot.DocumentID) {
				s := &docsbottest.FakeSyncs{Repo: r}
				_, err := s.MarkBackedUp(t.Context(), user, id, docsbot.BackedUp{RemoteID: "r2", Provider: "yandex"})
				require.NoError(t, err)
			},
			wantProvider: "yandex", wantRemote: "r2",
		},
		{
			name: "set remote id on another provider is ignored",
			doc:  docsbot.Document{UserID: user, RemoteID: "r1", BackupStatus: docsbot.BackupBackedUp},
			act: func(r *docsbottest.FakeRepo, id docsbot.DocumentID) {
				require.NoError(t, r.SetRemoteID(t.Context(), user, id, "yandex", "r9"))
			},
			wantProvider: docsbot.ProviderGoogle, wantRemote: "r1",
		},
		{
			name: "set remote id of another user is ignored",
			doc:  docsbot.Document{UserID: user, RemoteID: "r1", BackupStatus: docsbot.BackupBackedUp},
			act: func(r *docsbottest.FakeRepo, id docsbot.DocumentID) {
				require.NoError(t, r.SetRemoteID(t.Context(), "u2", id, docsbot.ProviderGoogle, "r9"))
			},
			wantProvider: docsbot.ProviderGoogle, wantRemote: "r1",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			doc := repo.Seed(tt.doc)
			if tt.act != nil {
				tt.act(repo, doc.ID)
			}
			require.Equal(t, tt.wantProvider, repo.Docs[doc.ID].BackupProvider)
			require.Equal(t, tt.wantRemote, repo.Docs[doc.ID].RemoteID)
		})
	}
}
