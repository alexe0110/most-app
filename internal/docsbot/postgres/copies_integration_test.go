//go:build integration

package postgres_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/db/dbtest"
)

func TestRepo_CopiesToCheck(t *testing.T) {
	pool := dbtest.New(t)
	repo := newAdapters(pool, noJobs{})
	ctx := t.Context()
	u := makeUser(t, repo, 620)
	user := docsbot.UserID(u.ID.String())
	other := makeUser(t, repo, 621)

	// Copies in Google: of account k, of an unknown account, of another
	// account; one in Yandex; and documents without a recorded copy.
	for _, uniq := range []string{"own", "unverified", "foreign-account"} {
		saveDocIn(t, repo, u, uniq, docsbot.ProviderGoogle)
	}
	saveDocIn(t, repo, u, "yandex", docsbot.ProviderYandex)
	saveDocIn(t, repo, u, "independent", docsbot.ProviderYandex)
	saveDoc(t, repo, u, "legacy", "failed")
	_, err := pool.Exec(ctx, `update documents set backup_status = 'failed', backup_reason = 'independent',
		created_at = now() - case tg_file_unique_id when 'independent' then interval '2 days' else interval '1 day' end
		where tg_file_unique_id in ('independent', 'legacy')`)
	require.NoError(t, err)
	saveDoc(t, repo, u, "failed", "failed")
	saveDoc(t, repo, u, "too-large", "too_large")
	saveDoc(t, repo, u, "no-remote", "backed_up")
	saveDocIn(t, repo, other, "other-user", docsbot.ProviderGoogle)
	_, err = pool.Exec(ctx, `update documents set backup_account = case tg_file_unique_id
		when 'own' then 'k' when 'foreign-account' then 'j' when 'other-user' then 'k' end,
		created_at = now() - case tg_file_unique_id when 'own' then interval '3 days' when 'unverified' then interval '2 days' else interval '1 day' end
		where tg_file_unique_id in ('own', 'unverified', 'foreign-account', 'other-user')`)
	require.NoError(t, err)

	byUnique := func(docs []docsbot.Document) []string {
		out := make([]string, 0, len(docs))
		for _, d := range docs {
			out = append(out, d.TgFileUniqueID)
		}
		return out
	}
	cursorAt := func(uniq string) docsbot.ExportCursor {
		t.Helper()
		d, err := repo.DocumentByFileUniqueID(ctx, user, uniq)
		require.NoError(t, err)
		return docsbot.ExportCursor{CreatedAt: d.CreatedAt, ID: d.ID}
	}
	tests := []struct {
		name      string
		q         docsbot.CopyQuery
		want      []string
		wantTotal int
		wantAfter int
	}{
		{"own and unverified copies, oldest first, not another account's", docsbot.CopyQuery{Provider: docsbot.ProviderGoogle, Account: "k", Limit: 10},
			[]string{"own", "unverified"}, 2, 2},
		{"an unknown connection account lists every copy", docsbot.CopyQuery{Provider: docsbot.ProviderGoogle, Limit: 10},
			[]string{"own", "unverified", "foreign-account"}, 3, 3},
		{"the provider filters, separate copies are left out", docsbot.CopyQuery{Provider: docsbot.ProviderYandex, Account: "k", Limit: 10},
			[]string{"yandex"}, 1, 1},
		{"the limit keeps the oldest", docsbot.CopyQuery{Provider: docsbot.ProviderGoogle, Account: "k", Limit: 1},
			[]string{"own"}, 2, 2},
		{"the cursor skips what was checked", docsbot.CopyQuery{Provider: docsbot.ProviderGoogle, Account: "k", After: cursorAt("own"), Limit: 10},
			[]string{"unverified"}, 2, 1},
		{"nothing after the last copy", docsbot.CopyQuery{Provider: docsbot.ProviderGoogle, Account: "k", After: cursorAt("unverified"), Limit: 10},
			[]string{}, 2, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			docs, err := repo.CopiesToCheck(ctx, user, tt.q)
			require.NoError(t, err)
			require.Equal(t, tt.want, byUnique(docs), "only the user's saved copies in the provider, not another account's")
			total, after, err := repo.CountCopiesToCheck(ctx, user, tt.q)
			require.NoError(t, err)
			require.Equal(t, tt.wantTotal, total)
			require.Equal(t, tt.wantAfter, after)
		})
	}
}
