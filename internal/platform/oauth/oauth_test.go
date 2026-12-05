package oauth

import (
	"context"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

func TestAuthURL(t *testing.T) {
	store := newFakeStore()
	svc := newTestService(t, store, nil, &fakeGoogle{})

	raw, err := svc.AuthURL(context.Background(), "user-1", "docs")
	require.NoError(t, err)

	u, err := url.Parse(raw)
	require.NoError(t, err)
	q := u.Query()
	require.Equal(t, "client-id", q.Get("client_id"))
	require.Equal(t, "https://most.example/oauth/google/callback", q.Get("redirect_uri"))
	require.Equal(t, "https://www.googleapis.com/auth/drive.file", q.Get("scope"))
	require.Equal(t, "offline", q.Get("access_type"))
	require.Equal(t, "consent", q.Get("prompt"))
	require.Equal(t, "S256", q.Get("code_challenge_method"))
	require.NotEmpty(t, q.Get("code_challenge"))

	state := q.Get("state")
	require.NotEmpty(t, state)
	saved, ok := store.states[state]
	require.True(t, ok, "state must be persisted")
	require.Equal(t, "user-1", saved.UserID)
	require.Equal(t, "docs", saved.Bot)
	require.Equal(t, "google", saved.Provider)
	require.NotEmpty(t, saved.Verifier)
	require.WithinDuration(t, time.Now().Add(stateTTL), saved.ExpiresAt, time.Minute)
}

func TestAuthURL_providerParams(t *testing.T) {
	svc := newTestService(t, newFakeStore(), nil, &fakeGoogle{})
	svc.provider.AuthParams = map[string]string{"force_confirm": "yes"}

	raw, err := svc.AuthURL(t.Context(), "user-1", "docs")
	require.NoError(t, err)

	u, err := url.Parse(raw)
	require.NoError(t, err)
	q := u.Query()
	require.Equal(t, "yes", q.Get("force_confirm"))
	require.Empty(t, q.Get("access_type"), "only the provider's own params are added")
	require.Equal(t, "S256", q.Get("code_challenge_method"))
}

func TestAuthURL_yandex(t *testing.T) {
	svc, err := New(Config{ClientID: "ya-id", ClientSecret: "ya-secret", TokenEncKey: keyB64(t, 0x09), PublicURL: "https://most.example"},
		Yandex("ya-id", "ya-secret"), newFakeStore(), nil, discardLog())
	require.NoError(t, err)
	const userID = "3f2b8c1e-0000-4000-8000-000000000001"

	consent := func(userID string) url.Values {
		t.Helper()
		raw, err := svc.AuthURL(t.Context(), userID, "docs")
		require.NoError(t, err)
		u, err := url.Parse(raw)
		require.NoError(t, err)
		require.Equal(t, "oauth.yandex.ru", u.Host)
		require.Equal(t, "/authorize", u.Path)
		return u.Query()
	}
	q := consent(userID)

	require.Equal(t, "ya-id", q.Get("client_id"))
	require.Equal(t, "https://most.example/oauth/yandex/callback", q.Get("redirect_uri"))
	require.Equal(t, "cloud_api:disk.app_folder", q.Get("scope"))
	require.Equal(t, "yes", q.Get("force_confirm"))
	require.Equal(t, "Most Docs", q.Get("device_name"))
	require.Equal(t, "S256", q.Get("code_challenge_method"))
	require.NotEmpty(t, q.Get("code_challenge"))

	device := q.Get("device_id")
	require.Regexp(t, `^[0-9a-f]{32}$`, device, "6-50 ASCII characters")
	require.NotContains(t, device, userID)
	require.Equal(t, device, consent(userID).Get("device_id"), "stable for one user")
	require.NotEqual(t, device, consent("another-user").Get("device_id"))
}

func TestService_CallbackPath(t *testing.T) {
	svc := newTestService(t, newFakeStore(), nil, &fakeGoogle{})
	require.Equal(t, "/oauth/google/callback", svc.CallbackPath())
}

func validState(value string) State {
	return State{
		Value:     value,
		UserID:    "user-1",
		Bot:       "docs",
		Provider:  "google",
		Verifier:  oauth2.GenerateVerifier(),
		ExpiresAt: time.Now().Add(stateTTL),
	}
}

func TestCallback_success(t *testing.T) {
	store := newFakeStore()
	var connectedUser, connectedProvider string
	onConnected := func(_ context.Context, userID, provider string) error {
		connectedUser, connectedProvider = userID, provider
		return nil
	}
	svc := newTestService(t, store, onConnected, &fakeGoogle{})
	store.states["state-1"] = validState("state-1")

	rec := doCallback(t, svc, "?code=auth-code&state=state-1")

	require.Equal(t, http.StatusFound, rec.Code)
	require.Equal(t, "https://t.me/most_files_bot", rec.Header().Get("Location"))

	ig, err := store.Integration(context.Background(), "user-1", "docs", "google")
	require.NoError(t, err)
	require.Equal(t, StatusActive, ig.Status)
	require.NotEmpty(t, ig.RefreshTokenEnc)
	require.NotContains(t, string(ig.RefreshTokenEnc), refreshPlaintext, "stored token must be encrypted")
	require.Equal(t, "user-1", connectedUser)
	require.Equal(t, "google", connectedProvider)
	_, ok := store.states["state-1"]
	require.False(t, ok, "state must be consumed")
}

func TestCallback_rejected(t *testing.T) {
	tests := []struct {
		name     string
		seed     *State // state to seed before the call, if any
		query    string
		provider string // the Service's provider name; "" keeps google
	}{
		{"user denied", nil, "?error=access_denied", ""},
		{"missing code", ptr(validState("st")), "?state=st", ""},
		{"unknown state", nil, "?code=auth-code&state=nope", ""},
		{"expired state", ptr(expiredState("old")), "?code=auth-code&state=old", ""},
		{"another provider's state", ptr(foreignState("ya")), "?code=auth-code&state=ya", ""},
		{"google state on the yandex callback", ptr(validState("g")), "?code=auth-code&state=g", "yandex"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newFakeStore()
			g := &fakeGoogle{}
			svc := newTestService(t, store, failConnect(t), g)
			if tt.provider != "" {
				svc.provider.Name = tt.provider
			}
			if tt.seed != nil {
				store.states[tt.seed.Value] = *tt.seed
			}

			rec := doCallback(t, svc, tt.query)

			require.Equal(t, http.StatusFound, rec.Code)
			require.Empty(t, store.integrations, "nothing is stored on a rejected callback")
			require.Zero(t, g.exchanges.Load(), "a rejected callback never exchanges the code")
		})
	}
}

func TestCallback_reusedStateRejected(t *testing.T) {
	store := newFakeStore()
	svc := newTestService(t, store, nil, &fakeGoogle{})
	store.states["st"] = validState("st")

	first := doCallback(t, svc, "?code=auth-code&state=st")
	require.Equal(t, http.StatusFound, first.Code)
	require.Len(t, store.integrations, 1)

	// Wipe the stored integration so a second (wrong) save would show up.
	store.integrations = map[string]Integration{}

	second := doCallback(t, svc, "?code=auth-code&state=st")
	require.Equal(t, http.StatusFound, second.Code)
	require.Empty(t, store.integrations, "a reused state must not store anything")
}

func TestCallback_noRefreshToken(t *testing.T) {
	store := newFakeStore()
	svc := newTestService(t, store, failConnect(t), &fakeGoogle{omitRefresh: true})
	store.states["st"] = validState("st")

	rec := doCallback(t, svc, "?code=auth-code&state=st")

	require.Equal(t, http.StatusFound, rec.Code)
	require.Empty(t, store.integrations)
}

func expiredState(value string) State {
	s := validState(value)
	s.ExpiresAt = time.Now().Add(-time.Minute)
	return s
}

func foreignState(value string) State {
	s := validState(value)
	s.Provider = "yandex"
	return s
}

func ptr(s State) *State { return &s }

// failConnect returns an OnConnected that fails the test if it is ever called.
func failConnect(t *testing.T) OnConnected {
	return func(context.Context, string, string) error {
		t.Error("OnConnected must not run on a rejected callback")
		return nil
	}
}

func TestNew_validatesProvider(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*Provider)
		wantErr string
	}{
		{"google is valid", func(*Provider) {}, ""},
		{"yandex is valid", func(p *Provider) { *p = Yandex("id", "secret") }, ""},
		{"empty name", func(p *Provider) { p.Name = "" }, "empty name"},
		{"empty callback path", func(p *Provider) { p.CallbackPath = "" }, "empty callback path"},
		{"empty token url", func(p *Provider) { p.Endpoint.TokenURL = "" }, "empty token url"},
		{"no revoke", func(p *Provider) { p.Revoke = nil }, "no revoke"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := Google()
			tt.mutate(&p)

			_, err := New(Config{TokenEncKey: keyB64(t, 0x09)}, p, newFakeStore(), nil, discardLog())

			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}
