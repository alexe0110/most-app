package gdrive

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestUpload_folderCacheIsPerAccount(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		account     string
		wantParent  string
		wantForeign []string
		wantCached  string // testAccount's entry afterwards
	}{
		{
			name: "the account's own folder is reused", account: testAccount,
			wantParent: "alive", wantCached: "alive",
		},
		{
			name: "another account never reads or replaces it", account: "account-b",
			wantParent:  "folder-Паспорт и ID",
			wantForeign: []string{"get:account-b:passport", "save:account-b:passport"},
			wantCached:  "alive",
		},
		{
			name: "an unknown account skips the cache", account: "",
			wantParent: "folder-Паспорт и ID", wantCached: "alive",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := &fakeDrive{}
			cache := newFakeCache()
			cache.ids["passport"] = "alive"
			svc := newService(t, d, fakeClients{}, cache)
			up := testUpload()
			up.Account = tt.account

			_, err := svc.Upload(context.Background(), "user-1", up)

			require.NoError(t, err)
			require.Equal(t, tt.wantParent, d.uploadParent)
			require.Equal(t, tt.wantForeign, cache.foreign)
			require.Equal(t, tt.wantCached, cache.ids["passport"])
			require.Empty(t, cache.deleted)
		})
	}
}

func TestUpload_cachedFolderMustBelongToAccountAndRoot(t *testing.T) {
	tests := []struct {
		name  string
		drive *fakeDrive
	}{
		{"another owner", &fakeDrive{foreignFolders: map[string]bool{"cached": true}}},
		{"another parent", &fakeDrive{folderParents: map[string][]string{"cached": {"other-root"}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cache := newFakeCache()
			cache.ids["passport"] = "cached"
			svc := newService(t, tt.drive, fakeClients{}, cache)
			_, err := svc.Upload(t.Context(), "user-1", testUpload())
			require.NoError(t, err)
			require.Equal(t, []string{"passport"}, cache.deleted)
			require.Equal(t, "folder-Паспорт и ID", tt.drive.uploadParent)
		})
	}
}
