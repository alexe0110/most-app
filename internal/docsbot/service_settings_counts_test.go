package docsbot_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
)

// seedEveryPlace stores one saved document per state a copy can be in, in both
// clouds and in both accounts, and returns them.
func seedEveryPlace(repo *docsbottest.FakeRepo) []docsbot.Document {
	const google, yandex = docsbot.ProviderGoogle, docsbot.ProviderYandex
	var docs []docsbot.Document
	add := func(d docsbot.Document) {
		d.UserID, d.Status, d.Category = user, docsbot.StatusSaved, docsbot.CatOther
		if d.BackupAccount == "-" { // made before accounts were known
			docs = append(docs, repo.SeedUnverified(d))
			return
		}
		docs = append(docs, repo.Seed(d))
	}
	for _, p := range []docsbot.Provider{google, yandex} {
		for _, account := range []docsbot.AccountKey{docsbottest.AccountA, accountB, "-"} {
			for _, sync := range []struct {
				status docsbot.SyncStatus
				reason string
			}{
				{docsbot.SyncOK, ""},
				{docsbot.SyncPending, ""},
				{docsbot.SyncPending, docsbot.SyncReasonInFlight},
				{docsbot.SyncFailed, ""},
				{docsbot.SyncFailed, docsbot.SyncReasonManual},
				{docsbot.SyncFailed, docsbot.SyncReasonUncertain},
				{docsbot.SyncMissing, ""},
			} {
				add(docsbot.Document{
					BackupStatus: docsbot.BackupBackedUp, BackupProvider: p, BackupAccount: account, RemoteID: string(sync.status),
					SyncStatus: sync.status, SyncReason: sync.reason,
				})
			}
		}
	}
	for _, d := range []docsbot.Document{
		{BackupStatus: docsbot.BackupFailed, BackupReason: docsbot.BackupReasonIndependent, BackupProvider: yandex},
		{BackupStatus: docsbot.BackupFailed, BackupReason: docsbot.BackupReasonIndependent},
		{BackupStatus: docsbot.BackupFailed, BackupReason: docsbot.BackupReasonManual},
		{BackupStatus: docsbot.BackupFailed, BackupReason: docsbot.BackupReasonUncertain},
		{BackupStatus: docsbot.BackupFailed},
		{BackupStatus: docsbot.BackupNone},
		{BackupStatus: docsbot.BackupTooLarge},
		{BackupStatus: docsbot.BackupPending},
		{BackupStatus: docsbot.BackupUploading},
	} {
		d.SyncStatus = docsbot.SyncOK // the column's default
		add(d)
	}
	return docs
}

// Whatever cloud is connected, every document is counted in exactly one place,
// and the numbers behind the buttons match what a press then does.
func TestService_Settings_countsAddUp(t *testing.T) {
	const google, yandex = docsbot.ProviderGoogle, docsbot.ProviderYandex
	tests := []struct {
		name           string
		chosen         docsbot.Provider
		connected      bool
		account        docsbot.AccountKey
		wantRestorable int
	}{
		{"no cloud", "", false, "", 0},
		{"Google Drive", google, true, docsbottest.AccountA, 1},
		{"Google Drive, another account", google, true, accountB, 1},
		{"Google Drive, access lost", google, false, docsbottest.AccountA, 0},
		{"Google Drive, account unknown", google, true, "", 0},
		{"Yandex Disk", yandex, true, docsbottest.AccountA, 1},
		{"Yandex Disk, another account", yandex, true, accountB, 1},
		{"Yandex Disk, access lost", yandex, false, docsbottest.AccountA, 0},
		{"Yandex Disk, account unknown", yandex, true, "", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			docs := seedEveryPlace(repo)
			repo.Chosen, repo.Account = tt.chosen, tt.account
			cloud := &copyCloud{
				FakeStorage: docsbottest.FakeStorage{IsConnected: tt.connected}, owner: tt.account,
				gone: map[string]bool{string(docsbot.SyncMissing): true},
			}
			svc := docsbottest.NewCloudsService(repo, docsbottest.TwoClouds(cloud, cloud), docsbottest.Ports{
				Files: docsbottest.FakeFiles{}, Uploads: &docsbottest.FakeUploads{Repo: repo}, Folders: repo,
				Status: docsbottest.NewFakeStatus(repo), Syncs: &docsbottest.FakeSyncs{Repo: repo},
			})

			v, err := svc.Settings(t.Context(), user)

			require.NoError(t, err)
			sum := v.InDrive + v.OtherAccount + v.OnlyTelegram + v.Unknown + v.Missing
			for _, c := range v.OtherClouds {
				sum += c.Count
			}
			require.Equal(t, len(docs), v.Total)
			require.Equal(t, v.Total, sum, "each document is in exactly one line")
			require.Equal(t, 6, v.Missing, "a file known to be gone is no copy, in whichever cloud it was")
			require.LessOrEqual(t, v.Pending+v.Failed, v.OnlyTelegram)
			require.Equal(t, tt.wantRestorable, v.Restorable)

			lookups := 0
			for after := (docsbot.CopyCursor{}); ; {
				res, err := svc.CheckCopies(t.Context(), user, after)
				require.NoError(t, err)
				lookups += res.Present + res.Missing + res.Unknown
				if res.Remaining == 0 {
					break
				}
				after = res.Next
			}
			require.Equal(t, lookups, v.Checkable, "the check is offered for the copies it asks about")
			restored := 0
			for _, d := range docs {
				if d.SyncStatus == docsbot.SyncMissing && svc.RetryBackup(t.Context(), user, d.ID, docsbot.CardMessage{}) == nil {
					restored++
				}
			}
			require.Equal(t, restored, v.Restorable, "the hint is for the documents their card uploads again")
		})
	}
}
