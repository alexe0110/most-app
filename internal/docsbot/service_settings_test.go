package docsbot_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
)

// Every cloud is revoked, the user's chosen one or not, and a failing revoke
// does not stop the others or the deletion.
func TestService_DeleteAllData_revokeFailureDoesNotBlockDeletion(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved})
	boom := errors.New("google unreachable")
	var googleRevoked, yandexRevoked bool
	uploads := &docsbottest.FakeUploads{Repo: repo}
	svc := docsbottest.NewCloudsService(repo, docsbottest.TwoClouds(
		docsbottest.FakeStorage{RevokeErr: boom, Revoked: &googleRevoked},
		docsbottest.FakeStorage{Revoked: &yandexRevoked},
	), docsbottest.Ports{Files: docsbottest.FakeFiles{}, Uploads: uploads, Folders: repo, Status: docsbottest.NewFakeStatus(repo), Syncs: &docsbottest.FakeSyncs{Repo: repo}})

	err := svc.DeleteAllData(t.Context(), user)

	require.ErrorIs(t, err, docsbot.ErrRevokeIncomplete)
	require.ErrorIs(t, err, boom)
	require.True(t, googleRevoked)
	require.True(t, yandexRevoked, "a cloud other than the chosen one is revoked too")
	require.Equal(t, []docsbot.UserID{user}, uploads.AllJobs)
	require.Equal(t, []docsbot.UserID{user}, repo.Deleted, "data must be deleted despite the revoke failure")
	require.Empty(t, repo.Docs)
}

// Settings and ChosenStorage name the chosen cloud whether it is connected or
// not; Storage is set only while it is connected.
func TestService_Settings(t *testing.T) {
	tests := []struct {
		name        string
		chosen      docsbot.Provider
		connected   bool // the chosen cloud
		wantStorage docsbot.Provider
	}{
		{"google connected", docsbot.ProviderGoogle, true, docsbot.ProviderGoogle},
		{"yandex connected", docsbot.ProviderYandex, true, docsbot.ProviderYandex},
		{"google revoked", docsbot.ProviderGoogle, false, ""},
		{"no cloud chosen", "", false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			repo.Chosen = tt.chosen
			repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupBackedUp})
			repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupBackedUp})
			repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupFailed})
			for i := 0; i < 3; i++ {
				repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupNone})
			}
			cloud := docsbottest.FakeStorage{IsConnected: tt.connected}
			svc := docsbottest.NewCloudsService(repo, docsbottest.TwoClouds(cloud, cloud), docsbottest.Ports{
				Files: docsbottest.FakeFiles{}, Uploads: &docsbottest.FakeUploads{Repo: repo}, Folders: repo, Status: docsbottest.NewFakeStatus(repo), Syncs: &docsbottest.FakeSyncs{Repo: repo},
			})

			view, err := svc.Settings(t.Context(), user)
			require.NoError(t, err)
			require.Equal(t, docsbot.SettingsView{
				Storage: tt.wantStorage, Chosen: tt.chosen, Total: 6, InDrive: 2, OnlyTelegram: 3, Failed: 1, InlineEnabled: true,
			}, view)

			chosen, err := svc.ChosenStorage(t.Context(), user)
			require.NoError(t, err)
			require.Equal(t, tt.chosen, chosen)
		})
	}
}

// A connect resets the folder cache of that cloud only; while another cloud is
// the chosen one the newcomer is disconnected again and nothing else changes.
func TestService_OnStorageConnected(t *testing.T) {
	errPlain := errors.New("any error but busy")
	tests := []struct {
		name             string
		chosen           docsbot.Provider
		connected        bool // the chosen cloud
		provider         docsbot.Provider
		wantErr          error
		wantGoogle       int // cached Google folders left
		wantYandex       int // cached Yandex folders left
		wantDisconnected bool
	}{
		{"reconnect of the active cloud", docsbot.ProviderGoogle, true, docsbot.ProviderGoogle, nil, 0, 1, false},
		{"reconnect of a revoked cloud", docsbot.ProviderGoogle, false, docsbot.ProviderGoogle, nil, 0, 1, false},
		{"another cloud while one is active", docsbot.ProviderGoogle, true, docsbot.ProviderYandex, docsbot.ErrStorageBusy, 2, 1, true},
		{"another cloud replaced a revoked one", docsbot.ProviderYandex, true, docsbot.ProviderYandex, nil, 2, 0, false},
		{"guard kept a choice revoked since", docsbot.ProviderGoogle, false, docsbot.ProviderYandex, docsbot.ErrStorageBusy, 2, 1, true},
		{"no storage for the provider is an error", docsbot.ProviderGoogle, true, "dropbox", errPlain, 2, 1, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			repo.Chosen = tt.chosen
			repo.Folders = map[docsbot.Category]string{"passport": "f1", "insurance": "f2"}
			repo.YandexFolders = map[docsbot.Category]string{"passport": "y1"}
			var disconnected bool
			google := docsbottest.FakeStorage{IsConnected: tt.connected && tt.chosen == docsbot.ProviderGoogle}
			yandex := docsbottest.FakeStorage{IsConnected: tt.connected && tt.chosen == docsbot.ProviderYandex, Disconnected: &disconnected}
			svc := docsbottest.NewCloudsService(repo, docsbottest.TwoClouds(google, yandex), docsbottest.Ports{
				Files: docsbottest.FakeFiles{}, Uploads: &docsbottest.FakeUploads{Repo: repo}, Folders: repo, Status: docsbottest.NewFakeStatus(repo), Syncs: &docsbottest.FakeSyncs{Repo: repo},
			})

			err := svc.OnStorageConnected(t.Context(), user, tt.provider)

			switch {
			case tt.wantErr == nil:
				require.NoError(t, err)
			case errors.Is(tt.wantErr, errPlain):
				require.Error(t, err)
				require.NotErrorIs(t, err, docsbot.ErrStorageBusy, "logged as an error, not as a refusal")
				require.Empty(t, repo.Events)
			default:
				require.ErrorIs(t, err, tt.wantErr)
				require.Empty(t, repo.Events, "a refused connect is no connect")
			}
			require.Len(t, repo.Folders, tt.wantGoogle)
			require.Len(t, repo.YandexFolders, tt.wantYandex)
			require.Equal(t, tt.wantDisconnected, disconnected)
		})
	}
}

func TestService_Disconnect(t *testing.T) {
	t.Run("disconnects, cancels uploads and resets stuck documents", func(t *testing.T) {
		repo := docsbottest.NewFakeRepo()
		var disconnected, revoked bool
		pending := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupPending})
		uploading := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupUploading})
		failed := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupFailed})
		other := repo.Seed(docsbot.Document{UserID: "other", Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupPending})
		uploads := &docsbottest.FakeUploads{Repo: repo}
		svc := docsbottest.NewService(repo, docsbottest.FakeStorage{Disconnected: &disconnected, Revoked: &revoked}, docsbottest.FakeFiles{}, uploads, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

		require.NoError(t, svc.Disconnect(t.Context(), user))
		require.True(t, disconnected)
		require.False(t, revoked, "user disconnect must not use Revoke")
		require.Equal(t, []docsbot.UserID{user}, uploads.Cancels)
		require.Empty(t, uploads.AllJobs, "sync and trash jobs stay on disconnect")
		require.Equal(t, docsbot.BackupNone, repo.Docs[pending.ID].BackupStatus)
		require.Equal(t, docsbot.BackupNone, repo.Docs[uploading.ID].BackupStatus)
		require.Equal(t, docsbot.BackupFailed, repo.Docs[failed.ID].BackupStatus)
		require.Equal(t, docsbot.BackupPending, repo.Docs[other.ID].BackupStatus, "other users untouched")
	})
	t.Run("drive failure is a hard error and cancels nothing", func(t *testing.T) {
		repo := docsbottest.NewFakeRepo()
		pending := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupPending})
		uploads := &docsbottest.FakeUploads{Repo: repo}
		svc := docsbottest.NewService(repo, docsbottest.FakeStorage{DisconnectErr: errors.New("boom")}, docsbottest.FakeFiles{}, uploads, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

		err := svc.Disconnect(t.Context(), user)
		require.Error(t, err)
		require.NotErrorIs(t, err, docsbot.ErrRevokeIncomplete)
		require.Empty(t, uploads.Cancels, "the integration is still active")
		require.Equal(t, docsbot.BackupPending, repo.Docs[pending.ID].BackupStatus)
	})
	t.Run("without a chosen cloud no cloud is touched", func(t *testing.T) {
		repo := docsbottest.NewFakeRepo()
		repo.Chosen = ""
		var googleOff, yandexOff bool
		uploads := &docsbottest.FakeUploads{Repo: repo}
		svc := docsbottest.NewCloudsService(repo, docsbottest.TwoClouds(
			docsbottest.FakeStorage{Disconnected: &googleOff}, docsbottest.FakeStorage{Disconnected: &yandexOff},
		), docsbottest.Ports{Files: docsbottest.FakeFiles{}, Uploads: uploads, Folders: repo, Status: docsbottest.NewFakeStatus(repo), Syncs: &docsbottest.FakeSyncs{Repo: repo}})

		require.NoError(t, svc.Disconnect(t.Context(), user))
		require.False(t, googleOff)
		require.False(t, yandexOff)
	})
	// Criterion 2: disconnect keeps stored documents — it must not delete them,
	// clear a backed-up doc's remote_id or change its backup_status.
	t.Run("leaves stored documents untouched", func(t *testing.T) {
		repo := docsbottest.NewFakeRepo()
		backed := repo.Seed(docsbot.Document{
			UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatPassport,
			BackupStatus: docsbot.BackupBackedUp, RemoteID: "drv-1",
		})
		onlyTg := repo.Seed(docsbot.Document{
			UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatOther,
			BackupStatus: docsbot.BackupNone,
		})
		uploads := &docsbottest.FakeUploads{Repo: repo}
		svc := docsbottest.NewService(repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{}, uploads, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

		require.NoError(t, svc.Disconnect(t.Context(), user))

		require.Empty(t, repo.Deleted, "disconnect must not delete user data")
		require.Len(t, repo.Docs, 2, "no documents removed")
		require.Equal(t, docsbot.BackupBackedUp, repo.Docs[backed.ID].BackupStatus, "backed-up status kept")
		require.Equal(t, "drv-1", repo.Docs[backed.ID].RemoteID, "remote_id kept")
		require.Equal(t, docsbot.BackupNone, repo.Docs[onlyTg.ID].BackupStatus, "telegram-only doc unchanged")
	})
}

func TestService_DeleteAllData(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved})
	var revoked bool
	uploads := &docsbottest.FakeUploads{Repo: repo}
	svc := docsbottest.NewService(repo, docsbottest.FakeStorage{Revoked: &revoked}, docsbottest.FakeFiles{}, uploads, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

	require.NoError(t, svc.DeleteAllData(t.Context(), user))
	require.True(t, revoked)
	require.Equal(t, []docsbot.UserID{user}, uploads.AllJobs, "every pending job goes with the data")
	require.Empty(t, uploads.Cancels)
	require.Equal(t, []docsbot.UserID{user}, repo.Deleted)
	require.Empty(t, repo.Docs)
}

func TestService_ExportAll(t *testing.T) {
	t.Run("not truncated", func(t *testing.T) {
		repo := docsbottest.NewFakeRepo()
		for i := 0; i < 3; i++ {
			repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved})
		}
		svc := docsbottest.NewService(repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

		exp, err := svc.ExportAll(t.Context(), user)
		require.NoError(t, err)
		require.Equal(t, 3, exp.Total)
		require.False(t, exp.Truncated)
		require.Len(t, exp.Docs, 3)
	})
	t.Run("truncated beyond the export limit", func(t *testing.T) {
		repo := docsbottest.NewFakeRepo()
		const n = 51 // exportLimit (50) + 1
		for i := 0; i < n; i++ {
			repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved})
		}
		svc := docsbottest.NewService(repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

		exp, err := svc.ExportAll(t.Context(), user)
		require.NoError(t, err)
		require.Equal(t, n, exp.Total)
		require.True(t, exp.Truncated)
		require.Len(t, exp.Docs, 50)
	})
}
