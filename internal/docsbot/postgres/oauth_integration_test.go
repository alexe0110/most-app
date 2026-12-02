//go:build integration

package postgres_test

import (
	"bytes"
	"encoding/base64"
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
	repo := newAdapters(dbtest.New(t), noJobs{})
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

	got, err := repo.TakeState(ctx, "state-700")
	require.NoError(t, err)
	require.Equal(t, u.ID.String(), got.UserID)
	require.Equal(t, "docs", got.Bot)
	require.Equal(t, "yandex", got.Provider)
	require.Equal(t, "verifier-700", got.Verifier)

	// Second take finds nothing: the state is single-use.
	_, err = repo.TakeState(ctx, "state-700")
	require.ErrorIs(t, err, oauth.ErrStateNotFound)
}

func TestRepo_Integration_statusRoundTrip(t *testing.T) {
	repo := newAdapters(dbtest.New(t), noJobs{})
	ctx := t.Context()
	u := makeUser(t, repo, 701)

	require.NoError(t, repo.SaveIntegration(ctx, u.ID.String(), "docs", "google", "active", []byte{0x01, 0x02}))

	ig, err := repo.Integration(ctx, u.ID.String(), "docs", "google")
	require.NoError(t, err)
	require.Equal(t, "active", ig.Status)
	require.Equal(t, []byte{0x01, 0x02}, ig.RefreshTokenEnc)

	require.NoError(t, repo.UpdateIntegrationStatus(ctx, u.ID.String(), "docs", "google", "revoked"))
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
			require.NoError(t, repo.SaveIntegration(ctx, uid, "docs", "yandex", oauth.StatusActive, []byte{0x01}))

			require.NoError(t, repo.ReplaceRefreshToken(ctx, uid, "docs", "yandex", oauth.TokenSwap{Old: tt.old, New: []byte{0x02}}))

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
					err = repo.SaveIntegration(ctx, uid, docsbot.BotName, "google", oauth.StatusActive, []byte{0x01})
				case "revoke":
					err = repo.UpdateIntegrationStatus(ctx, uid, docsbot.BotName, "google", oauth.StatusRevoked)
				case "disconnect":
					err = repo.UpdateIntegrationStatus(ctx, uid, docsbot.BotName, "google", oauth.StatusDisconnected)
				case "other-connect":
					err = repo.SaveIntegration(ctx, uid, otherBot, "google", oauth.StatusActive, []byte{0x01})
				case "other-disconnect":
					err = repo.UpdateIntegrationStatus(ctx, uid, otherBot, "google", oauth.StatusDisconnected)
				case "yandex":
					_, err = pool.Exec(ctx, `update docs_settings set storage_provider = 'yandex' where user_id = $1`, u.ID)
				case "yandex-connect":
					err = repo.SaveIntegration(ctx, uid, docsbot.BotName, "yandex", oauth.StatusActive, []byte{0x02})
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
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(google.Close)

	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x07}, 32))
	svc, err := oauth.New(oauth.Config{
		ClientID: "id", ClientSecret: "secret", TokenEncKey: key,
		PublicURL: "https://most.example", BotURL: "https://t.me/most_files_bot",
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

// googleAt is the Google provider pointed at a fake server at baseURL.
func googleAt(baseURL string) oauth.Provider {
	p := oauth.Google()
	p.Endpoint = oauth2.Endpoint{AuthURL: baseURL + "/auth", TokenURL: baseURL + "/token"}
	p.Revoke = oauth.GoogleRevoke(baseURL + "/revoke")
	return p
}
