//go:build integration

package postgres_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/db/dbtest"
	"github.com/alexe0110/most-app/internal/platform/oauth"
)

func TestBackups_folderCache(t *testing.T) {
	repo, user := domainRepo(t)
	ctx := t.Context()
	uid := string(user)

	_, ok, err := repo.FolderID(ctx, uid, "account-a", "passport")
	require.NoError(t, err)
	require.False(t, ok, "missing key")

	require.NoError(t, repo.SaveFolderID(ctx, uid, "account-a", "passport", "folder-1"))
	id, ok, err := repo.FolderID(ctx, uid, "account-a", "passport")
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "folder-1", id)

	require.NoError(t, repo.SaveFolderID(ctx, uid, "account-a", "passport", "folder-2"))
	id, _, err = repo.FolderID(ctx, uid, "account-a", "passport")
	require.NoError(t, err)
	require.Equal(t, "folder-2", id, "save replaces")

	require.NoError(t, repo.DeleteFolderID(ctx, uid, "account-a", "passport"))
	_, ok, err = repo.FolderID(ctx, uid, "account-a", "passport")
	require.NoError(t, err)
	require.False(t, ok)
}

// A cached folder belongs to the account that found it: no other account, no
// unknown one and no other user reads it, and a new consent keeps it.
func TestFolders_cacheIsPerAccount(t *testing.T) {
	pool := dbtest.New(t)
	repo := newAdapters(pool, noJobs{})
	user := docsbot.UserID(makeUser(t, repo, 700).ID.String())
	ctx := t.Context()
	uid := string(user)
	other := makeUser(t, repo, 701).ID.String()
	require.NoError(t, repo.SaveFolderID(ctx, uid, "account-a", "passport", "f-a"))
	require.NoError(t, repo.SaveFolderID(ctx, other, "account-b", "passport", "other-f"))
	// A row cached before accounts were known names none.
	_, err := pool.Exec(ctx, `insert into drive_folders (user_id, provider, category, drive_folder_id)
		values ($1::uuid, 'google', 'medical', 'legacy')`, uid)
	require.NoError(t, err)
	require.NoError(t, connectGrant(t, repo, oauth.State{UserID: uid, Bot: docsbot.BotName, Provider: "google"}, []byte("grant")))

	tests := []struct {
		name, account, category, want string
	}{
		{"its account finds it after a new consent", "account-a", "passport", "f-a"},
		{"another account does not", "account-b", "passport", ""},
		{"an unknown account does not", "", "passport", ""},
		{"a row of an unknown account is nobody's", "account-a", "medical", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id, ok, err := repo.FolderID(ctx, uid, tt.account, tt.category)
			require.NoError(t, err)
			require.Equal(t, tt.want != "", ok)
			require.Equal(t, tt.want, id)
			id, _, err = repo.CategoryFolderID(ctx, user, docsbot.ProviderGoogle, docsbot.AccountKey(tt.account), docsbot.Category(tt.category))
			require.NoError(t, err)
			require.Equal(t, tt.want, id, "the domain port reads the same cache")
		})
	}

	// Another account's delete and an unknown account's save leave the folder;
	// another account's save takes the category's slot.
	require.NoError(t, repo.DeleteFolderID(ctx, uid, "account-b", "passport"))
	require.NoError(t, repo.SaveFolderID(ctx, uid, "", "passport", "f-unknown"))
	id, _, err := repo.FolderID(ctx, uid, "account-a", "passport")
	require.NoError(t, err)
	require.Equal(t, "f-a", id)
	require.NoError(t, repo.SaveFolderID(ctx, uid, "account-b", "passport", "f-b"))
	_, ok, err := repo.FolderID(ctx, uid, "account-a", "passport")
	require.NoError(t, err)
	require.False(t, ok, "account a finds its folder by name again")
	id, _, err = repo.FolderID(ctx, uid, "account-b", "passport")
	require.NoError(t, err)
	require.Equal(t, "f-b", id)
	id, _, err = repo.FolderID(ctx, other, "account-b", "passport")
	require.NoError(t, err)
	require.Equal(t, "other-f", id, "other user's cache is untouched")
}

func TestFolders_categoryFolderID(t *testing.T) {
	repo, user := domainRepo(t)
	ctx := t.Context()

	require.NoError(t, repo.SaveFolderID(ctx, string(user), "account-a", "passport", "folder-x"))

	id, ok, err := repo.CategoryFolderID(ctx, user, docsbot.ProviderGoogle, "account-a", docsbot.Category("passport"))
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "folder-x", id)

	id, ok, err = repo.CategoryFolderID(ctx, user, docsbot.ProviderGoogle, "account-a", docsbot.Category("medical"))
	require.NoError(t, err)
	require.False(t, ok)
	require.Empty(t, id)

	id, ok, err = repo.CategoryFolderID(ctx, user, "yandex", "account-a", docsbot.Category("passport"))
	require.NoError(t, err)
	require.False(t, ok, "a Google folder is not the Yandex one")
	require.Empty(t, id)
}

// A folder reservation is seen by every user of the account together with its
// age, and is gone for all of them once cleared.
func TestFolders_reservationAge(t *testing.T) {
	pool := dbtest.New(t)
	repo := newAdapters(pool, noJobs{})
	ctx := t.Context()
	user, other := makeUser(t, repo, 700).ID.String(), makeUser(t, repo, 701).ID.String()
	pending := func(account, key string) (time.Duration, bool) {
		t.Helper()
		age, ok, err := repo.FolderPending(ctx, account, key)
		require.NoError(t, err)
		return age, ok
	}

	_, ok := pending("account-a", "!pending:x")
	require.False(t, ok)

	require.NoError(t, repo.ReserveFolder(ctx, user, "account-a", "!pending:x"))
	age, ok := pending("account-a", "!pending:x")
	require.True(t, ok)
	require.Less(t, age, time.Minute)
	for _, slot := range [][2]string{{"account-b", "!pending:x"}, {"account-a", "!pending:y"}} {
		_, ok = pending(slot[0], slot[1])
		require.False(t, ok, "%v is another folder", slot)
	}

	_, err := pool.Exec(ctx, `update drive_folders set created_at = now() - interval '3 minutes'`)
	require.NoError(t, err)
	age, ok = pending("account-a", "!pending:x")
	require.True(t, ok)
	require.InDelta(t, 3*time.Minute, age, float64(30*time.Second))

	require.NoError(t, repo.ReserveFolder(ctx, other, "account-a", "!pending:x"))
	age, _ = pending("account-a", "!pending:x")
	require.Less(t, age, time.Minute, "the latest reservation counts")

	require.NoError(t, repo.ClearFolderPending(ctx, other, "account-a", "!pending:x"))
	_, ok = pending("account-a", "!pending:x")
	require.False(t, ok, "no user keeps a reservation")
}
