//go:build integration

package postgres_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/db/dbtest"
	"github.com/alexe0110/most-app/internal/platform/oauth"
)

func TestRepo_OAuthState_oneShot(t *testing.T) {
	pool := dbtest.New(t)
	repo := newAdapters(pool, noJobs{})
	ctx := t.Context()
	u := makeUser(t, repo, 700)

	st := oauth.State{
		Value:     "state-700",
		UserID:    u.ID.String(),
		Bot:       "docs",
		Provider:  "yandex",
		Verifier:  "verifier-700",
		ExpiresAt: time.Now().Add(10 * time.Minute),
	}
	require.NoError(t, repo.SaveState(ctx, st))
	_, err := repo.ClaimState(ctx, oauth.Claim{State: st.Value, Private: "wrong", Bot: "other", Provider: st.Provider})
	require.ErrorIs(t, err, oauth.ErrStateNotFound)
	_, err = repo.ClaimState(ctx, oauth.Claim{State: st.Value, Private: "wrong", Bot: st.Bot, Provider: "google"})
	require.ErrorIs(t, err, oauth.ErrStateNotFound)

	got, err := repo.ClaimState(ctx, oauth.Claim{State: "state-700", Private: "private-700", Bot: "docs", Provider: "yandex"})
	require.NoError(t, err)
	require.Equal(t, u.ID.String(), got.UserID)
	require.Equal(t, "docs", got.Bot)
	require.Equal(t, "yandex", got.Provider)
	require.Equal(t, "verifier-700", got.Verifier)

	// Second take finds nothing: the state is single-use.
	_, err = repo.ClaimState(ctx, oauth.Claim{State: "state-700", Private: "private-700", Bot: "docs", Provider: "yandex"})
	require.ErrorIs(t, err, oauth.ErrStateNotFound)
	// Legacy rows may predate a previous deletion and cannot be trusted.
	_, err = pool.Exec(ctx, "insert into oauth_states (state, user_id, bot, provider, verifier, expires_at) values ('legacy', $1, 'docs', 'yandex', 'legacy-verifier', now() + interval '10 minutes')", u.ID)
	require.NoError(t, err)
	_, err = repo.ClaimState(ctx, oauth.Claim{State: "legacy", Private: "legacy-claim", Bot: "docs", Provider: "yandex"})
	require.ErrorIs(t, err, oauth.ErrStateNotFound)
}

func TestRepo_Integration_statusRoundTrip(t *testing.T) {
	repo := newAdapters(dbtest.New(t), noJobs{})
	ctx := t.Context()
	u := makeUser(t, repo, 701)

	require.NoError(t, connectGrant(t, repo, oauth.State{UserID: u.ID.String(), Bot: "docs", Provider: "google"}, []byte{0x01, 0x02}))

	ig, err := repo.Integration(ctx, u.ID.String(), "docs", "google")
	require.NoError(t, err)
	require.Equal(t, "active", ig.Status)
	require.Equal(t, []byte{0x01, 0x02}, ig.RefreshTokenEnc)

	require.NoError(t, revokeGrant(ctx, repo, u.ID.String(), "docs", "google"))
	ig, err = repo.Integration(ctx, u.ID.String(), "docs", "google")
	require.NoError(t, err)
	require.Equal(t, "revoked", ig.Status)

	_, err = repo.Integration(ctx, u.ID.String(), "docs", "unknown")
	require.ErrorIs(t, err, oauth.ErrNoIntegration)
}

func TestOAuthStore_ReplaceRefreshToken(t *testing.T) {
	tests := []struct {
		name string
		old  []byte
		want []byte
	}{
		{"old matches: replaced", []byte{0x01}, []byte{0x02}},
		{"old differs (a reconnect landed): untouched", []byte{0x09}, []byte{0x01}},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newAdapters(dbtest.New(t), noJobs{})
			ctx := t.Context()
			uid := makeUser(t, repo, int64(720+i)).ID.String()
			require.NoError(t, connectGrant(t, repo, oauth.State{UserID: uid, Bot: "docs", Provider: "yandex"}, []byte{0x01}))

			require.NoError(t, repo.ReplaceRefreshToken(ctx, uid, "docs", "yandex", oauth.TokenSwap{Old: tt.old, New: []byte{0x02}, Status: oauth.StatusActive}))

			ig, err := repo.Integration(ctx, uid, "docs", "yandex")
			require.NoError(t, err)
			require.Equal(t, tt.want, ig.RefreshTokenEnc)
			require.Equal(t, oauth.StatusActive, ig.Status)
		})
	}
}

// The chosen cloud follows the user's own actions: connecting picks it, a
// disconnect clears it, a revoked grant keeps it (the user is asked to reconnect
// the same cloud). A second cloud takes over only from one whose integration is
// no longer active. Other bots' integrations leave it alone, and the row's other
// settings stay.
func TestOAuthStore_storageProviderFollowsIntegration(t *testing.T) {
	const otherBot = "calendar"
	tests := []struct {
		name string
		// connect, revoke, disconnect (the docs bot), other-connect, other-disconnect
		// (another bot of the series), yandex (the user chose Yandex meanwhile), or
		// yandex-connect (the docs bot connects Yandex)
		steps []string
		want  *string
	}{
		{"connect chooses the cloud", []string{"connect"}, new("google")},
		{"revoked keeps the choice", []string{"connect", "revoke"}, new("google")},
		{"disconnect clears the choice", []string{"connect", "disconnect"}, nil},
		{"reconnect chooses again", []string{"connect", "disconnect", "connect"}, new("google")},
		{"disconnect keeps another chosen cloud", []string{"connect", "yandex", "disconnect"}, new("yandex")},
		{"another bot's connect chooses nothing", []string{"other-connect"}, nil},
		{"another bot's disconnect keeps the choice", []string{"connect", "other-connect", "other-disconnect"}, new("google")},
		{"a second cloud does not replace an active one", []string{"connect", "yandex-connect"}, new("google")},
		{"a second cloud replaces a revoked one", []string{"connect", "revoke", "yandex-connect"}, new("yandex")},
		{"a second cloud after a disconnect is chosen", []string{"connect", "disconnect", "yandex-connect"}, new("yandex")},
		{"the active cloud is chosen again on reconnect", []string{"connect", "yandex-connect", "connect"}, new("google")},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := dbtest.New(t)
			repo := newAdapters(pool, noJobs{})
			ctx := t.Context()
			u := makeUser(t, repo, int64(710+i))
			uid := u.ID.String()
			chosen, err := repo.StorageProvider(ctx, docsbot.UserID(uid))
			require.NoError(t, err)
			require.Empty(t, chosen, "no settings row: no cloud")
			require.NoError(t, repo.SetInlineEnabled(ctx, docsbot.UserID(uid), false))

			for _, step := range tt.steps {
				var err error
				switch step {
				case "connect":
					err = connectGrant(t, repo, oauth.State{UserID: uid, Bot: docsbot.BotName, Provider: "google"}, []byte{0x01})
				case "revoke":
					err = revokeGrant(ctx, repo, uid, docsbot.BotName, "google")
				case "disconnect":
					err = disconnectGrant(ctx, repo, uid, docsbot.BotName, "google")
				case "other-connect":
					err = connectGrant(t, repo, oauth.State{UserID: uid, Bot: otherBot, Provider: "google"}, []byte{0x01})
				case "other-disconnect":
					err = disconnectGrant(ctx, repo, uid, otherBot, "google")
				case "yandex":
					_, err = pool.Exec(ctx, `update docs_settings set storage_provider = 'yandex' where user_id = $1`, u.ID)
				case "yandex-connect":
					err = connectGrant(t, repo, oauth.State{UserID: uid, Bot: docsbot.BotName, Provider: "yandex"}, []byte{0x02})
				}
				require.NoError(t, err, step)
			}

			var storage *string
			var inline bool
			require.NoError(t, pool.QueryRow(ctx,
				`select storage_provider, inline_enabled from docs_settings where user_id = $1`, u.ID).Scan(&storage, &inline))
			require.Equal(t, tt.want, storage)
			require.False(t, inline, "other settings are kept")
			var want docsbot.Provider
			if tt.want != nil {
				want = docsbot.Provider(*tt.want)
			}
			chosen, err = repo.StorageProvider(ctx, docsbot.UserID(uid))
			require.NoError(t, err)
			require.Equal(t, want, chosen)
		})
	}
}

// TestOAuthFlow_tokenEncryptedAtRest runs a full callback against a DB-backed
// store and a fake Google, then reads the raw column to prove the refresh token
// is never stored in the clear.
func TestOAuthFlow_tokenEncryptedAtRest(t *testing.T) {
	const refreshPlaintext = "refresh-super-secret"

	pool := dbtest.New(t)
	repo := newAdapters(pool, noJobs{})
	ctx := t.Context()
	u := makeUser(t, repo, 702)

	google := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/token") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"access_token":"at","token_type":"Bearer","expires_in":3600,"refresh_token":"`+refreshPlaintext+`"}`)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/about") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"user":{"permissionId":"perm-702"}}`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(google.Close)

	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x07}, 32))
	svc, err := oauth.New(oauth.Config{
		ClientID: "id", ClientSecret: "secret", TokenEncKey: key,
		PublicURL: "https://most.example", Bot: "docs",
		BotURL: "https://t.me/most_files_bot",
	}, googleAt(google.URL), repo, nil, slog.New(slog.DiscardHandler))
	require.NoError(t, err)

	// Seed a valid state in the DB, as AuthURL would.
	require.NoError(t, repo.SaveState(ctx, oauth.State{
		Value:     "state-702",
		UserID:    u.ID.String(),
		Bot:       "docs",
		Provider:  "google",
		Verifier:  oauth2.GenerateVerifier(),
		ExpiresAt: time.Now().Add(10 * time.Minute),
	}))

	req := httptest.NewRequestWithContext(ctx, http.MethodGet, svc.CallbackPath()+"?code=auth-code&state=state-702", nil)
	rec := httptest.NewRecorder()
	svc.Callback()(rec, req)
	require.Equal(t, http.StatusFound, rec.Code)

	var raw []byte
	require.NoError(t, pool.QueryRow(ctx,
		"select refresh_token_enc from integrations where user_id = $1", u.ID).Scan(&raw))
	require.NotEmpty(t, raw)
	require.NotContains(t, string(raw), refreshPlaintext, "refresh token must be encrypted at rest")
}

func revokeGrant(ctx context.Context, repo oauth.Store, userID, bot, provider string) error {
	ig, err := repo.Integration(ctx, userID, bot, provider)
	if err != nil {
		return err
	}
	_, err = repo.RevokeMatching(ctx, userID, bot, provider, ig.RefreshTokenEnc)
	return err
}

func disconnectGrant(ctx context.Context, repo oauth.Store, userID, bot, provider string) error {
	ig, err := repo.BeginDisconnect(ctx, userID, bot, provider)
	if errors.Is(err, oauth.ErrNoIntegration) {
		return nil
	}
	if err != nil {
		return err
	}
	return repo.CompleteDisconnect(ctx, userID, bot, provider, ig)
}

// connectGrant follows the same persistence protocol as a successful callback.
func connectGrant(t *testing.T, repo oauth.Store, st oauth.State, enc []byte) error {
	t.Helper()
	st.Value = oauth2.GenerateVerifier()
	st = claimGrant(t, repo, st)
	_, err := repo.Finalize(t.Context(), st, oauth.Grant{RefreshTokenEnc: enc, AccountKey: "test-account"})
	return err
}

func claimGrant(t *testing.T, repo oauth.Store, st oauth.State) oauth.State {
	t.Helper()
	st.Verifier = oauth2.GenerateVerifier()
	if st.ExpiresAt.IsZero() {
		st.ExpiresAt = time.Now().Add(10 * time.Minute)
	}
	require.NoError(t, repo.SaveState(t.Context(), st))
	claimed, err := repo.ClaimState(t.Context(), oauth.Claim{State: st.Value, Private: oauth2.GenerateVerifier(), Bot: st.Bot, Provider: st.Provider})
	require.NoError(t, err)
	return claimed
}

func TestOAuthStore_finalizeLifecycle(t *testing.T) {
	for _, name := range []string{"delete first", "complete first", "disconnect", "newer completes first", "rollback", "delete rollback", "expired"} {
		t.Run(name, func(t *testing.T) {
			pool := dbtest.New(t)
			repo := newAdapters(pool, noJobs{})
			ctx := t.Context()
			u := makeUser(t, repo, 750)
			uid := u.ID.String()
			attempt := func(provider, value string) oauth.State {
				return claimGrant(t, repo, oauth.State{UserID: uid, Bot: docsbot.BotName, Provider: provider, Value: value})
			}
			old := attempt("google", "old")
			yandex := attempt("yandex", "independent")
			finish := func(st oauth.State) error {
				_, err := repo.Finalize(ctx, st, oauth.Grant{RefreshTokenEnc: []byte(st.Value)})
				return err
			}
			switch name {
			case "delete first":
				require.NoError(t, repo.DeleteUserData(ctx, docsbot.UserID(uid)))
				require.ErrorIs(t, repo.SaveState(ctx, oauth.State{Value: "inactive", UserID: uid, Bot: docsbot.BotName, Provider: "google", Verifier: "verifier", ExpiresAt: time.Now().Add(time.Minute)}), oauth.ErrStateNotFound)
				require.Equal(t, u.ID, makeUser(t, repo, 750).ID)
				require.ErrorIs(t, finish(old), oauth.ErrStateNotFound)
				require.ErrorIs(t, finish(yandex), oauth.ErrStateNotFound)
			case "complete first":
				require.NoError(t, finish(old))
				require.ErrorIs(t, finish(old), oauth.ErrStateNotFound)
				require.NoError(t, repo.DeleteUserData(ctx, docsbot.UserID(uid)))
				require.Equal(t, u.ID, makeUser(t, repo, 750).ID)
				require.ErrorIs(t, finish(yandex), oauth.ErrStateNotFound)
			case "disconnect":
				require.NoError(t, disconnectGrant(ctx, repo, uid, docsbot.BotName, "google"))
				require.ErrorIs(t, finish(old), oauth.ErrStateNotFound)
				require.NoError(t, finish(yandex))
				return
			case "newer completes first":
				newer := attempt("google", "newer")
				require.NoError(t, finish(newer))
				require.ErrorIs(t, finish(old), oauth.ErrStateNotFound)
				result, err := repo.Finalize(ctx, yandex, oauth.Grant{RefreshTokenEnc: []byte("refused")})
				require.NoError(t, err)
				require.True(t, result.Busy)
				ig, err := repo.Integration(ctx, uid, docsbot.BotName, "google")
				require.NoError(t, err)
				require.Equal(t, []byte(newer.Value), ig.RefreshTokenEnc)
				_, err = repo.Integration(ctx, uid, docsbot.BotName, "yandex")
				require.ErrorIs(t, err, oauth.ErrNoIntegration)
				return
			case "expired":
				_, err := pool.Exec(ctx, "update oauth_states set expires_at = now() - interval '1 second' where state = $1", old.Value)
				require.NoError(t, err)
				require.ErrorIs(t, finish(old), oauth.ErrStateNotFound)
			case "delete rollback":
				_, err := pool.Exec(ctx, "alter table users add constraint reject_delete check (deleted_at is null)")
				require.NoError(t, err)
				require.Error(t, repo.DeleteUserData(ctx, docsbot.UserID(uid)))
				require.NoError(t, finish(old), "the failed deletion must leave its claim intact")
				return
			case "rollback":
				_, err := pool.Exec(ctx, "alter table events add constraint reject_connect check (name <> 'drive_connected')")
				require.NoError(t, err)
				require.Error(t, finish(old))
				_, err = repo.ClaimState(ctx, oauth.Claim{State: "old", Private: "retry", Bot: docsbot.BotName, Provider: "google"})
				require.ErrorIs(t, err, oauth.ErrStateNotFound)
				require.NoError(t, repo.DiscardClaim(ctx, old))
				_, err = pool.Exec(ctx, "alter table events drop constraint reject_connect")
				require.NoError(t, err)
			}
			_, err := repo.Integration(ctx, uid, docsbot.BotName, "google")
			require.ErrorIs(t, err, oauth.ErrNoIntegration)
			chosen, err := repo.StorageProvider(ctx, docsbot.UserID(uid))
			require.NoError(t, err)
			require.Empty(t, chosen)
			require.NoError(t, finish(attempt("google", "fresh")))
		})
	}
}

// googleAt is the Google provider pointed at a fake server at baseURL.
func googleAt(baseURL string) oauth.Provider {
	p := oauth.Google()
	p.Endpoint = oauth2.Endpoint{AuthURL: baseURL + "/auth", TokenURL: baseURL + "/token"}
	p.Revoke = oauth.GoogleRevoke(baseURL + "/revoke")
	p.Subject = oauth.GoogleSubject(baseURL + "/about")
	return p
}
