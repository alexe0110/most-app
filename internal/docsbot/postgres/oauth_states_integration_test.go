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

func TestOAuthStore_cancelExactAttempt(t *testing.T) {
	for _, claimed := range []bool{false, true} {
		t.Run(map[bool]string{false: "pending", true: "in flight"}[claimed], func(t *testing.T) {
			pool := dbtest.New(t)
			repo := newAdapters(pool, noJobs{})
			ctx := t.Context()
			uid := makeUser(t, repo, 755).ID.String()
			other := makeUser(t, repo, 756).ID.String()
			cancelled := oauth.State{Value: "cancel", UserID: uid, Bot: docsbot.BotName, Provider: "google", Verifier: "verifier", ExpiresAt: time.Now().Add(time.Minute)}
			require.NoError(t, repo.SaveState(ctx, cancelled))
			claim := oauth.Claim{State: cancelled.Value, Private: "private", Bot: cancelled.Bot, Provider: cancelled.Provider}
			var attempt oauth.State
			if claimed {
				var err error
				attempt, err = repo.ClaimState(ctx, claim)
				require.NoError(t, err)
			}
			id := oauth.CancellationID(cancelled.Value)
			require.NoError(t, repo.CancelState(ctx, other, cancelled.Bot, cancelled.Provider, id))
			require.NoError(t, repo.CancelState(ctx, uid, cancelled.Bot, "yandex", id))
			var count int
			require.NoError(t, pool.QueryRow(ctx, "select count(*) from oauth_states where state = $1", id).Scan(&count))
			require.Equal(t, 1, count, "another owner or provider cannot cancel this attempt")
			fresh := claimGrant(t, repo, oauth.State{Value: "fresh", UserID: uid, Bot: docsbot.BotName, Provider: "google"})
			yandex := claimGrant(t, repo, oauth.State{Value: "independent", UserID: uid, Bot: docsbot.BotName, Provider: "yandex"})
			require.NoError(t, repo.CancelState(ctx, uid, cancelled.Bot, cancelled.Provider, id))
			if claimed {
				_, err := repo.Finalize(ctx, attempt, oauth.Grant{RefreshTokenEnc: []byte("obsolete")})
				require.ErrorIs(t, err, oauth.ErrStateNotFound)
			} else {
				_, err := repo.ClaimState(ctx, claim)
				require.ErrorIs(t, err, oauth.ErrStateNotFound)
			}
			_, err := repo.Finalize(ctx, fresh, oauth.Grant{RefreshTokenEnc: []byte("current")})
			require.NoError(t, err)
			require.NoError(t, repo.CancelState(ctx, uid, fresh.Bot, fresh.Provider, fresh.Value))
			ig, err := repo.Integration(ctx, uid, fresh.Bot, fresh.Provider)
			require.NoError(t, err)
			require.Equal(t, []byte("current"), ig.RefreshTokenEnc)
			result, err := repo.Finalize(ctx, yandex, oauth.Grant{RefreshTokenEnc: []byte("independent")})
			require.NoError(t, err)
			require.True(t, result.Busy, "independent attempt was not cancelled")
		})
	}
}
