package docsbot_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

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
	require.Equal(t, []docsbot.UserID{user}, repo.Deleted, "data must be deleted despite the revoke failure")
	require.Empty(t, repo.Docs)
}

// Settings and ChosenStorage name the chosen cloud whether it is connected or
// not; Storage is set only while it is connected. InDrive counts the active
// cloud only, OtherClouds the rest, every copy without one; a document in any
// cloud is not Telegram-only.
func TestService_Settings(t *testing.T) {
	tests := []struct {
		name            string
		chosen          docsbot.Provider
		connected       bool // the chosen cloud
		inGoogle        int
		inYandex        int
		wantStorage     docsbot.Provider
		wantInDrive     int
		wantOtherClouds []docsbot.CloudCount
	}{
		{"google connected", docsbot.ProviderGoogle, true, 2, 0, docsbot.ProviderGoogle, 2, nil},
		{"yandex connected", docsbot.ProviderYandex, true, 0, 2, docsbot.ProviderYandex, 2, nil},
		{"google revoked", docsbot.ProviderGoogle, false, 2, 0, "", 0, []docsbot.CloudCount{{Provider: docsbot.ProviderGoogle, Count: 2}}},
		{"no cloud chosen", "", false, 0, 2, "", 0, []docsbot.CloudCount{{Provider: docsbot.ProviderYandex, Count: 2}}},
		{"no cloud chosen, no copies", "", false, 0, 0, "", 0, nil},
		{
			"yandex active, most documents in google", docsbot.ProviderYandex, true, 79, 1, docsbot.ProviderYandex, 1,
			[]docsbot.CloudCount{{Provider: docsbot.ProviderGoogle, Count: 79}},
		},
		{
			"google active, some in yandex", docsbot.ProviderGoogle, true, 1, 2, docsbot.ProviderGoogle, 1,
			[]docsbot.CloudCount{{Provider: docsbot.ProviderYandex, Count: 2}},
		},
		{
			"no cloud chosen, documents in two clouds", "", false, 3, 2, "", 0,
			[]docsbot.CloudCount{{Provider: docsbot.ProviderGoogle, Count: 3}, {Provider: docsbot.ProviderYandex, Count: 2}},
		},
		{
			"documents in two clouds, access to the chosen one lost", docsbot.ProviderYandex, false, 3, 2, "", 0,
			[]docsbot.CloudCount{{Provider: docsbot.ProviderYandex, Count: 2}, {Provider: docsbot.ProviderGoogle, Count: 3}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			repo.Chosen = tt.chosen
			for p, n := range map[docsbot.Provider]int{docsbot.ProviderGoogle: tt.inGoogle, docsbot.ProviderYandex: tt.inYandex} {
				for range n {
					repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupBackedUp, BackupProvider: p})
				}
			}
			repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupFailed})
			for i := 0; i < 3; i++ {
				repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupNone})
			}
			for range 2 {
				repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupPending})
			}
			cloud := docsbottest.FakeStorage{IsConnected: tt.connected}
			svc := docsbottest.NewCloudsService(repo, docsbottest.TwoClouds(cloud, cloud), docsbottest.Ports{
				Files: docsbottest.FakeFiles{}, Uploads: &docsbottest.FakeUploads{Repo: repo}, Folders: repo, Status: docsbottest.NewFakeStatus(repo), Syncs: &docsbottest.FakeSyncs{Repo: repo},
			})

			view, err := svc.Settings(t.Context(), user)
			retryable, uploadable := 0, 0
			if tt.connected {
				retryable, uploadable = 1, 4
			}
			require.NoError(t, err)
			require.Equal(t, docsbot.SettingsView{
				Storage: tt.wantStorage, Chosen: tt.chosen, Total: tt.inGoogle + tt.inYandex + 6, InDrive: tt.wantInDrive,
				OtherClouds: tt.wantOtherClouds, OnlyTelegram: 6, Pending: 2, Failed: 1, Retryable: retryable, Uploadable: uploadable,
			}, view)

			chosen, err := svc.ChosenStorage(t.Context(), user)
			require.NoError(t, err)
			require.Equal(t, tt.chosen, chosen)
		})
	}
}

func TestService_Disconnect(t *testing.T) {
	t.Run("delegates disconnect to selected storage", func(t *testing.T) {
		repo := docsbottest.NewFakeRepo()
		var disconnected, revoked bool
		uploads := &docsbottest.FakeUploads{Repo: repo}
		svc := docsbottest.NewService(repo, docsbottest.FakeStorage{Disconnected: &disconnected, Revoked: &revoked}, docsbottest.FakeFiles{}, uploads, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

		require.NoError(t, svc.Disconnect(t.Context(), user))
		require.True(t, disconnected)
		require.False(t, revoked, "user disconnect must not use Revoke")
	})
	t.Run("drive failure is a hard error and cancels nothing", func(t *testing.T) {
		repo := docsbottest.NewFakeRepo()
		pending := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupPending})
		uploads := &docsbottest.FakeUploads{Repo: repo}
		svc := docsbottest.NewService(repo, docsbottest.FakeStorage{DisconnectErr: errors.New("boom")}, docsbottest.FakeFiles{}, uploads, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

		err := svc.Disconnect(t.Context(), user)
		require.Error(t, err)
		require.NotErrorIs(t, err, docsbot.ErrRevokeIncomplete)
		require.Equal(t, docsbot.BackupPending, repo.Docs[pending.ID].BackupStatus)
	})
	t.Run("superseded disconnect leaves later lifecycle alone", func(t *testing.T) {
		repo := docsbottest.NewFakeRepo()
		pending := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupPending})
		uploads := &docsbottest.FakeUploads{Repo: repo}
		svc := docsbottest.NewService(repo, docsbottest.FakeStorage{DisconnectErr: docsbot.ErrStorageChanged}, docsbottest.FakeFiles{}, uploads, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})
		require.ErrorIs(t, svc.Disconnect(t.Context(), user), docsbot.ErrStorageChanged)
		require.Equal(t, docsbot.BackupPending, repo.Docs[pending.ID].BackupStatus)
		require.Empty(t, repo.Events)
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

	require.Equal(t, []docsbot.UserID{user}, repo.Deleted)
	require.Empty(t, repo.Docs)
}

func TestService_ExportAll(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	// seed stores n saved documents a minute apart, ids d00.., all at the same
	// time when sameTime is set (the cursor then orders them by id).
	// The first inbox of them are saved to Inbox.
	seed := func(repo *docsbottest.FakeRepo, n int, sameTime bool, inbox int) []docsbot.Document {
		out := make([]docsbot.Document, 0, n)
		for i := range n {
			at := base
			if !sameTime {
				at = base.Add(time.Duration(i) * time.Minute)
			}
			cat := docsbot.CatOther
			if i < inbox {
				cat = docsbot.CatInbox
			}
			out = append(out, repo.Seed(docsbot.Document{
				ID: docsbot.DocumentID(fmt.Sprintf("d%02d", i)), UserID: user, Status: docsbot.StatusSaved, CreatedAt: at, Category: cat,
			}))
		}
		return out
	}
	cursorAt := func(d docsbot.Document) docsbot.ExportCursor {
		return docsbot.ExportCursor{CreatedAt: d.CreatedAt, ID: d.ID}
	}
	tests := []struct {
		name          string
		n             int
		sameTime      bool
		after         func([]docsbot.Document) docsbot.ExportCursor
		wantFirst     int // index of the first document in the page; -1 for an empty page
		wantLen       int
		wantRemaining int
		wantNextPage  int
		inbox         int // documents saved to Inbox, the oldest first
	}{
		{"fits one page", 3, false, nil, 0, 3, 0, 0, 0},
		{"first page of 51", 51, false, nil, 0, 50, 1, 1, 0},
		{"exactly one page", 50, false, nil, 0, 50, 0, 0, 0},
		{"second page of 51", 51, false, func(d []docsbot.Document) docsbot.ExportCursor { return cursorAt(d[49]) }, 50, 1, 0, 0, 0},
		{"page of 120 leaves a full next page", 120, false, nil, 0, 50, 70, 50, 0},
		{"same created_at: the id breaks the tie", 60, true, func(d []docsbot.Document) docsbot.ExportCursor { return cursorAt(d[49]) }, 50, 10, 0, 0, 0},
		{"cursor past the last document", 3, false, func(d []docsbot.Document) docsbot.ExportCursor { return cursorAt(d[2]) }, -1, 0, 0, 0, 0},
		{"nothing saved", 0, false, nil, -1, 0, 0, 0, 0},
		{"Inbox documents are exported like any other", 3, false, nil, 0, 3, 0, 0, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			docs := seed(repo, tt.n, tt.sameTime, tt.inbox)
			svc := docsbottest.NewService(repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})
			var after docsbot.ExportCursor
			if tt.after != nil {
				after = tt.after(docs)
			}

			exp, err := svc.ExportAll(t.Context(), user, after)

			require.NoError(t, err)
			require.Len(t, exp.Docs, tt.wantLen)
			require.Equal(t, tt.wantRemaining, exp.Remaining)
			require.Equal(t, tt.wantNextPage, exp.NextPage())
			if tt.wantFirst < 0 {
				require.Equal(t, after, exp.Next, "an empty page keeps the cursor")
				return
			}
			require.Equal(t, docs[tt.wantFirst].ID, exp.Docs[0].ID)
			require.Equal(t, cursorAt(exp.Docs[len(exp.Docs)-1]), exp.Next, "the next page starts after the last sent")
		})
	}
}

func TestService_Settings_yandexOutcomes(t *testing.T) {
	for _, tt := range []struct {
		name                         string
		independent, failed, unknown int
	}{
		{"six confirmed legacy copies", 6, 0, 0},
		{"six definite failures", 0, 6, 0},
		{"mixed", 2, 3, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			repo.Chosen = docsbot.ProviderYandex
			for reason, n := range map[docsbot.BackupReason]int{docsbot.BackupReasonIndependent: tt.independent, docsbot.BackupReasonQuota: tt.failed, docsbot.BackupReasonManual: tt.unknown} {
				for range n {
					repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupFailed, BackupReason: reason})
				}
			}
			svc := docsbottest.NewCloudsService(repo, docsbottest.TwoClouds(docsbottest.FakeStorage{}, docsbottest.FakeStorage{IsConnected: true}), docsbottest.Ports{Files: docsbottest.FakeFiles{}, Uploads: &docsbottest.FakeUploads{Repo: repo}, Folders: repo, Status: docsbottest.NewFakeStatus(repo), Syncs: &docsbottest.FakeSyncs{Repo: repo}})
			view, err := svc.Settings(t.Context(), user)
			require.NoError(t, err)
			require.Equal(t, tt.independent, view.InDrive)
			require.Equal(t, tt.failed, view.OnlyTelegram)
			require.Equal(t, tt.failed, view.Retryable)
			require.Equal(t, tt.unknown, view.Unknown)

			repo.Chosen = ""
			view, err = svc.Settings(t.Context(), user)
			require.NoError(t, err)
			var separate []docsbot.CloudCount
			if tt.independent > 0 {
				separate = []docsbot.CloudCount{{Provider: docsbot.ProviderYandex, Count: tt.independent}}
			}
			require.Equal(t, separate, view.OtherClouds, "separate copies are on Yandex Disk, connected or not")
			require.Equal(t, tt.unknown, view.Unknown)
		})
	}
}

func TestService_Settings_retryUnavailableWithUnknownAccount(t *testing.T) {
	for _, provider := range []docsbot.Provider{docsbot.ProviderGoogle, docsbot.ProviderYandex} {
		t.Run(string(provider), func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			repo.Chosen, repo.Account = provider, ""
			repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupFailed, BackupReason: docsbot.BackupReasonQuota})
			uploads := &docsbottest.FakeUploads{Repo: repo}
			svc := docsbottest.NewCloudsService(repo, docsbot.Storages{provider: docsbottest.FakeStorage{IsConnected: true}}, docsbottest.Ports{Files: docsbottest.FakeFiles{}, Uploads: uploads, Folders: repo, Status: docsbottest.NewFakeStatus(repo), Syncs: &docsbottest.FakeSyncs{Repo: repo}})
			view, err := svc.Settings(t.Context(), user)
			require.NoError(t, err)
			require.True(t, view.AccountUnknown)
			require.Equal(t, 1, view.Failed)
			require.Zero(t, view.Retryable)
			require.Zero(t, view.Uploadable)
			_, ok, err := svc.RetryFailed(t.Context(), user, 1, 2)
			require.ErrorIs(t, err, docsbot.ErrCloudNotReady)
			require.False(t, ok)
			require.Empty(t, uploads.Requeued)
		})
	}
}

// The cloud count is the copies recorded in the active cloud, of its account
// or of one not known yet: an unknown account is not a missing copy. Copies
// of another account or in another cloud are counted apart, each document
// once. Opening the screen never calls the cloud.
func TestService_Settings_recordedCopies(t *testing.T) {
	const google, yandex = docsbot.ProviderGoogle, docsbot.ProviderYandex
	type copies struct {
		own, unverified, otherAccount, otherCloud, independent, failed, tooLarge, pending int
	}
	tests := []struct {
		name           string
		provider       docsbot.Provider
		account        docsbot.AccountKey // the connection's, "" unknown
		seed           copies
		wantInDrive    int
		wantOther      int
		wantClouds     []docsbot.CloudCount
		wantUnknownAcc bool
	}{
		{"6 confirmed and 78 unverified are 84", google, docsbottest.AccountA, copies{own: 6, unverified: 78}, 84, 0, nil, false},
		{"0 confirmed and 78 unverified are 78", google, docsbottest.AccountA, copies{unverified: 78}, 78, 0, nil, false},
		{"another account is counted apart", google, docsbottest.AccountA, copies{own: 2, unverified: 1, otherAccount: 3}, 3, 3, nil, false},
		{"another cloud is counted apart", google, docsbottest.AccountA, copies{own: 1, otherCloud: 2}, 1, 0,
			[]docsbot.CloudCount{{Provider: yandex, Count: 2}}, false},
		{"yandex: own, unverified and independent copies", yandex, docsbottest.AccountA, copies{own: 2, unverified: 3, independent: 2}, 7, 0, nil, false},
		{"unknown connection account", google, "", copies{own: 2}, 2, 0, nil, true},
		{"unknown connection account with failed uploads", google, "", copies{own: 2, failed: 1}, 2, 0, nil, true},
		{"too large and pending copies are not in the cloud count", google, docsbottest.AccountA, copies{own: 1, tooLarge: 2, pending: 3}, 1, 0, nil, false},
		{"known account with failed uploads", google, docsbottest.AccountA, copies{failed: 1}, 0, 0, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			repo.Chosen, repo.Account = tt.provider, tt.account
			other := yandex
			if tt.provider == yandex {
				other = google
			}
			seed := func(n int, d docsbot.Document, keepUnknown bool) {
				for range n {
					d.UserID, d.Status = user, docsbot.StatusSaved
					if keepUnknown {
						repo.SeedUnverified(d)
						continue
					}
					repo.Seed(d)
				}
			}
			copyIn := func(p docsbot.Provider, account docsbot.AccountKey) docsbot.Document {
				return docsbot.Document{BackupStatus: docsbot.BackupBackedUp, BackupProvider: p, RemoteID: "r", BackupAccount: account}
			}
			seed(tt.seed.own, copyIn(tt.provider, tt.account), tt.account == "")
			seed(tt.seed.unverified, copyIn(tt.provider, ""), true)
			seed(tt.seed.otherAccount, copyIn(tt.provider, accountB), false)
			seed(tt.seed.otherCloud, copyIn(other, ""), true)
			seed(tt.seed.independent, docsbot.Document{BackupStatus: docsbot.BackupFailed, BackupReason: docsbot.BackupReasonIndependent}, false)
			seed(tt.seed.tooLarge, docsbot.Document{BackupStatus: docsbot.BackupTooLarge}, false)
			seed(tt.seed.pending, docsbot.Document{BackupStatus: docsbot.BackupPending}, false)
			seed(tt.seed.failed, docsbot.Document{BackupStatus: docsbot.BackupFailed, BackupReason: docsbot.BackupReasonQuota}, false)
			var calls []string
			var exists, uploads int
			var revoked, disconnected bool
			cloud := docsbottest.FakeStorage{IsConnected: true, Calls: &calls, ExistsCalls: &exists, Uploads: &uploads, Revoked: &revoked, Disconnected: &disconnected}
			svc := docsbottest.NewCloudsService(repo, docsbot.Storages{tt.provider: cloud, other: cloud}, docsbottest.Ports{
				Files: docsbottest.FakeFiles{}, Uploads: &docsbottest.FakeUploads{Repo: repo}, Folders: repo, Status: docsbottest.NewFakeStatus(repo), Syncs: &docsbottest.FakeSyncs{Repo: repo},
			})

			view, err := svc.Settings(t.Context(), user)

			require.NoError(t, err)
			require.Equal(t, tt.wantInDrive, view.InDrive)
			require.Equal(t, tt.wantOther, view.OtherAccount)
			require.Equal(t, tt.wantClouds, view.OtherClouds)
			require.Equal(t, tt.wantUnknownAcc, view.AccountUnknown)
			require.Equal(t, tt.seed.failed, view.Failed)
			require.Equal(t, tt.seed.pending, view.Pending)
			require.Equal(t, view.Total, view.InDrive+view.OtherAccount+view.OnlyTelegram+view.Unknown+tt.seed.otherCloud, "each document once")
			require.Empty(t, calls, "settings never calls the cloud")
			require.Zero(t, exists+uploads)
			require.False(t, revoked || disconnected)
		})
	}
}
