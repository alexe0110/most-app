//go:build integration

package postgres_test

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/db/dbtest"
	"github.com/alexe0110/most-app/internal/platform/oauth"
)

// A consent for the connected cloud, by account: the same account renews the
// grant, another one is refused while the grant works and replaces it once the
// grant is revoked or disconnected. An unknown account on either side cannot
// prove a renewal, so the active grant is kept.
func TestOAuthStore_finalizeAccounts(t *testing.T) {
	tests := []struct {
		name string
		// a, b, unknown: a consent for that account; revoke, disconnect.
		steps       []string
		wantStatus  string
		wantAccount string
		wantGen     int64
		wantToken   string // "" when none is kept
		// the last consent's outcome
		wantRefused, wantChanged bool
	}{
		{"first consent", []string{"a"}, oauth.StatusActive, "a", 1, "a", false, false},
		{"same account renews", []string{"a", "a"}, oauth.StatusActive, "a", 2, "a", false, false},
		{"other account while active is refused", []string{"a", "b"}, oauth.StatusActive, "a", 1, "a", true, false},
		{"other account after a revoke", []string{"a", "revoke", "b"}, oauth.StatusActive, "b", 2, "b", false, true},
		{"other account after a disconnect", []string{"a", "disconnect", "b"}, oauth.StatusActive, "b", 2, "b", false, true},
		{"back to the first account", []string{"a", "disconnect", "b", "disconnect", "a"}, oauth.StatusActive, "a", 3, "a", false, true},
		{"unknown stored account must disconnect", []string{"unknown", "b"}, oauth.StatusActive, "", 1, "unknown", true, false},
		{"unknown new account is refused", []string{"a", "unknown"}, oauth.StatusActive, "a", 1, "a", true, false},
		{"disconnect drops the token, keeps the account", []string{"a", "disconnect"}, oauth.StatusDisconnected, "a", 1, "", false, false},
		{"a second disconnect has nothing to drop", []string{"a", "disconnect", "disconnect"}, oauth.StatusDisconnected, "a", 1, "", false, false},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := dbtest.New(t)
			repo := newAdapters(pool, noJobs{})
			ctx := t.Context()
			uid := makeUser(t, repo, int64(760+i)).ID.String()
			var result oauth.ConnectionResult
			for j, step := range tt.steps {
				var err error
				switch step {
				case "revoke":
					err = revokeGrant(ctx, repo, uid, docsbot.BotName, "google")
				case "disconnect":
					err = disconnectGrant(ctx, repo, uid, docsbot.BotName, "google")
				default:
					account := step
					if step == "unknown" {
						account = ""
					}
					st := claimGrant(t, repo, oauth.State{UserID: uid, Bot: docsbot.BotName, Provider: "google", Value: fmt.Sprint(step, j)})
					result, err = repo.Finalize(ctx, st, oauth.Grant{RefreshTokenEnc: []byte(step), AccountKey: account})
					_, again := repo.Finalize(ctx, st, oauth.Grant{RefreshTokenEnc: []byte(step), AccountKey: account})
					require.ErrorIs(t, again, oauth.ErrStateNotFound, "every consent consumes its attempt")
				}
				require.NoError(t, err, step)
			}

			ig, err := repo.Integration(ctx, uid, docsbot.BotName, "google")
			require.NoError(t, err)
			require.Equal(t, tt.wantStatus, ig.Status)
			require.Equal(t, tt.wantAccount, ig.AccountKey)
			require.Equal(t, tt.wantGen, ig.Generation)
			if tt.wantToken == "" {
				require.Empty(t, ig.RefreshTokenEnc)
			} else {
				require.Equal(t, []byte(tt.wantToken), ig.RefreshTokenEnc)
			}
			require.Equal(t, tt.wantRefused, result.Busy)
			require.Equal(t, tt.wantRefused, result.OtherAccount)
			require.Equal(t, tt.wantChanged, result.AccountChanged)
			if tt.wantStatus == oauth.StatusActive {
				require.Equal(t, ig, result.Guard, "the guard is the stored grant")
				chosen, err := repo.StorageProvider(ctx, docsbot.UserID(uid))
				require.NoError(t, err)
				require.Equal(t, docsbot.ProviderGoogle, chosen)
			}
			var connects int
			require.NoError(t, pool.QueryRow(ctx,
				"select count(*) from events where user_id = $1::uuid and name = 'drive_connected'", uid).Scan(&connects))
			refused := 0
			if tt.wantRefused {
				refused = 1
			}
			require.Equal(t, countConsents(tt.steps)-refused, connects, "a refused consent writes nothing")
		})
	}
}

func countConsents(steps []string) int {
	n := 0
	for _, s := range steps {
		if s != "revoke" && s != "disconnect" {
			n++
		}
	}
	return n
}

// Two consents for different accounts racing after a revoke: the user and
// integration locks let exactly one of them in, and the other sees it.
func TestOAuthStore_finalizeAccountsRace(t *testing.T) {
	repo := newAdapters(dbtest.New(t), noJobs{})
	ctx := t.Context()
	uid := makeUser(t, repo, 770).ID.String()
	// Account a must be known: an unknown stored account proves no change.
	first := claimGrant(t, repo, oauth.State{UserID: uid, Bot: docsbot.BotName, Provider: "google", Value: "a"})
	_, err := repo.Finalize(ctx, first, oauth.Grant{RefreshTokenEnc: []byte("a"), AccountKey: "a"})
	require.NoError(t, err)
	require.NoError(t, revokeGrant(ctx, repo, uid, docsbot.BotName, "google"))
	accounts := []string{"b", "c"}
	claims := make([]oauth.State, len(accounts))
	for i, account := range accounts {
		claims[i] = claimGrant(t, repo, oauth.State{UserID: uid, Bot: docsbot.BotName, Provider: "google", Value: account})
	}

	results := make([]oauth.ConnectionResult, len(accounts))
	errs := make([]error, len(accounts))
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i, account := range accounts {
		wg.Go(func() {
			<-start
			results[i], errs[i] = repo.Finalize(ctx, claims[i], oauth.Grant{RefreshTokenEnc: []byte(account), AccountKey: account})
		})
	}
	close(start)
	wg.Wait()

	var winner string
	for i, account := range accounts {
		if errs[i] == nil && !results[i].Busy {
			require.Empty(t, winner, "only one consent gets in")
			require.True(t, results[i].AccountChanged)
			winner = account
			continue
		}
		// The loser either finds its attempt superseded by the newer winner or
		// the other account already active.
		if errs[i] != nil {
			require.ErrorIs(t, errs[i], oauth.ErrStateNotFound)
		} else {
			require.True(t, results[i].OtherAccount)
		}
	}
	require.NotEmpty(t, winner)
	ig, err := repo.Integration(ctx, uid, docsbot.BotName, "google")
	require.NoError(t, err)
	require.Equal(t, winner, ig.AccountKey)
	require.Equal(t, []byte(winner), ig.RefreshTokenEnc)
	require.Equal(t, int64(2), ig.Generation)
}

// An unknown account is filled only into the grant the lookup used.
func TestOAuthStore_SetAccountKey(t *testing.T) {
	tests := []struct {
		name     string
		stored   string // the stored account; "" unknown
		revoke   bool
		expected func(oauth.Integration) oauth.Integration
		want     string
	}{
		{"fills the unknown account", "", false, func(ig oauth.Integration) oauth.Integration { return ig }, "k"},
		{"keeps a known account", "a", false, func(ig oauth.Integration) oauth.Integration { return ig }, "a"},
		{"skips a newer consent", "", false, func(ig oauth.Integration) oauth.Integration { ig.Generation--; return ig }, ""},
		{"skips a rotated token", "", false, func(ig oauth.Integration) oauth.Integration { ig.RefreshTokenEnc = []byte("older"); return ig }, ""},
		{"skips a revoked grant", "", true, func(ig oauth.Integration) oauth.Integration { return ig }, ""},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newAdapters(dbtest.New(t), noJobs{})
			ctx := t.Context()
			uid := makeUser(t, repo, int64(780+i)).ID.String()
			st := claimGrant(t, repo, oauth.State{UserID: uid, Bot: docsbot.BotName, Provider: "yandex", Value: "s"})
			_, err := repo.Finalize(ctx, st, oauth.Grant{RefreshTokenEnc: []byte("grant"), AccountKey: tt.stored})
			require.NoError(t, err)
			ig, err := repo.Integration(ctx, uid, docsbot.BotName, "yandex")
			require.NoError(t, err)
			expected := tt.expected(ig)
			if tt.revoke {
				require.NoError(t, revokeGrant(ctx, repo, uid, docsbot.BotName, "yandex"))
			}

			require.NoError(t, repo.SetAccountKey(ctx, uid, docsbot.BotName, "yandex", "k", expected))

			got, err := repo.Integration(ctx, uid, docsbot.BotName, "yandex")
			require.NoError(t, err)
			require.Equal(t, tt.want, got.AccountKey)
			require.Equal(t, ig.Generation, got.Generation, "filling an account is not a new consent")
		})
	}
}

// A Google token refresh learns the account of a grant stored without one,
// unless a reconnect replaced the grant while the provider was being asked.
// Yandex, whose lookup is best effort, asks only at a consent.
func TestOAuthFlow_refreshFillsAccountOnce(t *testing.T) {
	tests := []struct {
		name, provider string
		reconnect      bool
		wantFilled     bool
		wantLookups    int32 // account lookups made by the refresh
	}{
		{name: "google fills", provider: "google", wantFilled: true, wantLookups: 1},
		{name: "google reconnect wins", provider: "google", reconnect: true, wantLookups: 1},
		{name: "yandex waits for a consent", provider: "yandex"},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := dbtest.New(t)
			repo := newAdapters(pool, noJobs{})
			ctx := t.Context()
			uid := makeUser(t, repo, int64(790+i)).ID.String()
			var accountUp atomic.Bool
			var lookups atomic.Int32
			var onAccount func()
			fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case strings.HasSuffix(r.URL.Path, "/token"):
					_, _ = io.WriteString(w, `{"access_token":"at","token_type":"bearer","expires_in":3600,"refresh_token":"refresh-1"}`)
				case strings.HasSuffix(r.URL.Path, "/about") || strings.HasSuffix(r.URL.Path, "/info"):
					if !accountUp.Load() {
						w.WriteHeader(http.StatusServiceUnavailable)
						return
					}
					lookups.Add(1)
					if onAccount != nil {
						onAccount()
					}
					_, _ = io.WriteString(w, `{"id":"1000034426","login":"ivan","user":{"permissionId":"1000034426"}}`)
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(fake.Close)
			svc := accountService(t, repo, tt.provider, fake.URL)
			// Google refuses a consent without its account; Yandex connects unknown.
			accountUp.Store(tt.provider == "google")
			require.NoError(t, repo.SaveState(ctx, oauth.State{
				Value: "s", UserID: uid, Bot: docsbot.BotName, Provider: tt.provider,
				Verifier: oauth2.GenerateVerifier(), ExpiresAt: time.Now().Add(10 * time.Minute),
			}))
			rec := httptest.NewRecorder()
			svc.Callback()(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, svc.CallbackPath()+"?code=c&state=s", nil))
			require.Equal(t, http.StatusFound, rec.Code)
			// A grant from before accounts were known.
			_, err := pool.Exec(ctx, `update integrations set account_key = null where user_id = $1::uuid`, uid)
			require.NoError(t, err)
			ig, err := repo.Integration(ctx, uid, docsbot.BotName, tt.provider)
			require.NoError(t, err)
			require.Equal(t, oauth.StatusActive, ig.Status)

			accountUp.Store(true)
			lookups.Store(0)
			if tt.reconnect {
				// Claimed up front: the hook runs on the server's goroutine.
				st := claimGrant(t, repo, oauth.State{UserID: uid, Bot: docsbot.BotName, Provider: tt.provider, Value: "again"})
				onAccount = func() {
					assert.NoError(t, revokeGrant(ctx, repo, uid, docsbot.BotName, tt.provider))
					_, err := repo.Finalize(ctx, st, oauth.Grant{RefreshTokenEnc: []byte("newer")})
					assert.NoError(t, err)
				}
			}
			_, err = svc.AccessToken(ctx, uid, docsbot.BotName)
			require.NoError(t, err)

			got, err := repo.Integration(ctx, uid, docsbot.BotName, tt.provider)
			require.NoError(t, err)
			require.Equal(t, tt.wantLookups, lookups.Load())
			if tt.reconnect {
				require.Empty(t, got.AccountKey, "the lookup spoke for the older grant")
				require.Equal(t, []byte("newer"), got.RefreshTokenEnc)
				return
			}
			if !tt.wantFilled {
				require.Empty(t, got.AccountKey)
				return
			}
			require.NotEmpty(t, got.AccountKey)
			require.NotContains(t, got.AccountKey, "1000034426", "the stored account is opaque")
			require.Equal(t, ig.Generation, got.Generation)
		})
	}
}

// accountService is the OAuth service of provider ("google" or "yandex")
// against a fake at baseURL.
func accountService(t *testing.T, store oauth.Store, provider, baseURL string) *oauth.Service {
	t.Helper()
	p := googleAt(baseURL)
	if provider == "yandex" {
		p = oauth.Yandex("id", "secret")
		p.Endpoint = oauth2.Endpoint{AuthURL: baseURL + "/auth", TokenURL: baseURL + "/token"}
		p.Revoke = oauth.YandexRevoke(baseURL+"/revoke", "id", "secret")
		p.Subject = oauth.YandexSubject(baseURL + "/info")
	}
	svc, err := oauth.New(oauth.Config{
		ClientID: "id", ClientSecret: "secret",
		TokenEncKey: base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x07}, 32)),
		PublicURL:   "https://most.example", Bot: docsbot.BotName,
		BotURL: "https://t.me/most_files_bot",
	}, p, store, nil, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	return svc
}
