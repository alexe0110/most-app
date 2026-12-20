package oauth

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

func TestRevoke(t *testing.T) {
	store := newFakeStore()
	svc := newTestService(t, store, nil, &fakeGoogle{})
	seedIntegration(t, svc, store, StatusActive)

	require.NoError(t, svc.Revoke(context.Background(), "user-1", "docs"))

	ig, err := store.Integration(context.Background(), "user-1", "docs", "google")
	require.NoError(t, err)
	require.Equal(t, StatusRevoked, ig.Status)
}

func TestRevokeBestEffort(t *testing.T) {
	t.Run("google failure still revokes locally", func(t *testing.T) {
		store := newFakeStore()
		svc := newTestService(t, store, nil, &fakeGoogle{revokeStatus: http.StatusInternalServerError})
		seedIntegration(t, svc, store, StatusActive)

		require.NoError(t, svc.RevokeBestEffort(context.Background(), "user-1", "docs"))

		ig, err := store.Integration(context.Background(), "user-1", "docs", "google")
		require.NoError(t, err)
		require.Equal(t, StatusRevoked, ig.Status, "a failed Google revoke still disables the integration locally")
	})
	t.Run("failed refresh for an access-token revoke still revokes locally", func(t *testing.T) {
		store := newFakeStore()
		svc := newTestService(t, store, nil, &fakeGoogle{refreshStatus: http.StatusServiceUnavailable})
		svc.provider.RevokeNeedsAccess = true
		called := false
		svc.provider.Revoke = func(context.Context, *http.Client, *oauth2.Token) error {
			called = true
			return nil
		}
		seedIntegration(t, svc, store, StatusActive)

		require.NoError(t, svc.RevokeBestEffort(context.Background(), "user-1", "docs"))

		require.False(t, called, "no access token, nothing to send to the provider")
		ig, err := store.Integration(context.Background(), "user-1", "docs", "google")
		require.NoError(t, err)
		require.Equal(t, StatusRevoked, ig.Status)
		require.Empty(t, svc.tokens.locks, "the lock is released")
	})
	t.Run("no integration is a no-op", func(t *testing.T) {
		store := newFakeStore()
		svc := newTestService(t, store, nil, &fakeGoogle{})

		require.NoError(t, svc.RevokeBestEffort(context.Background(), "user-1", "docs"))
	})
}

func TestDisconnectBestEffort(t *testing.T) {
	t.Run("marks disconnected", func(t *testing.T) {
		store := newFakeStore()
		svc := newTestService(t, store, nil, &fakeGoogle{})
		seedIntegration(t, svc, store, StatusActive)

		require.NoError(t, svc.DisconnectBestEffort(context.Background(), "user-1", "docs"))

		ig, err := store.Integration(context.Background(), "user-1", "docs", "google")
		require.NoError(t, err)
		require.Equal(t, StatusDisconnected, ig.Status)
	})
	t.Run("google failure still disconnects locally", func(t *testing.T) {
		store := newFakeStore()
		svc := newTestService(t, store, nil, &fakeGoogle{revokeStatus: http.StatusInternalServerError})
		seedIntegration(t, svc, store, StatusActive)

		require.NoError(t, svc.DisconnectBestEffort(context.Background(), "user-1", "docs"))

		ig, err := store.Integration(context.Background(), "user-1", "docs", "google")
		require.NoError(t, err)
		require.Equal(t, StatusDisconnected, ig.Status)
	})
	t.Run("no integration is a no-op", func(t *testing.T) {
		store := newFakeStore()
		svc := newTestService(t, store, nil, &fakeGoogle{})

		require.NoError(t, svc.DisconnectBestEffort(context.Background(), "user-1", "docs"))
	})
	t.Run("the token is not kept and not revoked twice", func(t *testing.T) {
		store := newFakeStore()
		g := &fakeGoogle{}
		svc := newTestService(t, store, nil, g)
		seedIntegration(t, svc, store, StatusActive)

		require.NoError(t, svc.DisconnectBestEffort(context.Background(), "user-1", "docs"))
		require.NoError(t, svc.DisconnectBestEffort(context.Background(), "user-1", "docs"))

		ig, err := store.Integration(context.Background(), "user-1", "docs", "google")
		require.NoError(t, err)
		require.Equal(t, StatusDisconnected, ig.Status)
		require.Empty(t, ig.RefreshTokenEnc, "a disconnected account keeps no token")
		require.Equal(t, int32(1), g.revokes.Load(), "nothing is left to revoke the second time")
	})
}

func TestDisconnectBestEffort_previousUserLifecycle(t *testing.T) {
	for _, completed := range []bool{true, false} {
		t.Run(fmt.Sprint(completed), func(t *testing.T) {
			store := newFakeStore()
			oldService := newTestService(t, store, nil, &fakeGoogle{})
			newService := newTestService(t, store, nil, &fakeGoogle{})
			seedIntegration(t, oldService, store, StatusActive)
			entered := make(chan struct{})
			release := make(chan struct{})
			oldService.provider.Revoke = func(ctx context.Context, _ *http.Client, _ *oauth2.Token) error {
				close(entered)
				select {
				case <-release:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- oldService.DisconnectBestEffort(ctx, "user-1", "docs") }()
			select {
			case <-entered:
			case <-ctx.Done():
				t.Fatal("provider revoke did not start")
			}
			store.mu.Lock()
			clear(store.states)
			clear(store.integrations)
			store.states["fresh"] = validState("fresh")
			store.mu.Unlock()
			var before Integration
			if completed {
				doCallback(t, newService, "?code=fresh-code&state=fresh")
				var err error
				before, err = store.Integration(t.Context(), "user-1", "docs", "google")
				require.NoError(t, err)
				require.Equal(t, StatusActive, before.Status)
			}
			close(release)
			require.ErrorIs(t, <-done, ErrDisconnectSuperseded)
			if completed {
				after, err := store.Integration(t.Context(), "user-1", "docs", "google")
				require.NoError(t, err)
				require.Equal(t, before, after)
			} else {
				require.Contains(t, store.states, "fresh", "fresh pending consent survives stale disconnect")
				doCallback(t, newService, "?code=fresh-code&state=fresh")
				ig, err := store.Integration(t.Context(), "user-1", "docs", "google")
				require.NoError(t, err)
				require.Equal(t, StatusActive, ig.Status)
			}
		})
	}
}

func TestRevoke_hungEndpointTimesOut(t *testing.T) {
	store := newFakeStore()
	svc := newTestService(t, store, nil, &fakeGoogle{})
	svc.provider.Revoke = GoogleRevoke(hangingGoogle(t).URL)
	svc.httpClient = &http.Client{Timeout: 50 * time.Millisecond}
	seedIntegration(t, svc, store, StatusActive)

	require.Error(t, svc.Revoke(t.Context(), "user-1", "docs"))
	// The best-effort variant still ends up marked revoked locally.
	require.NoError(t, svc.RevokeBestEffort(t.Context(), "user-1", "docs"))
	ig, err := store.Integration(t.Context(), "user-1", "docs", "google")
	require.NoError(t, err)
	require.Equal(t, StatusRevoked, ig.Status)
}

func TestRevoke_dropsCacheAndRevokesAtProvider(t *testing.T) {
	tests := []struct {
		name   string
		revoke func(*Service, context.Context, string, string) error
	}{
		{"revoke", (*Service).Revoke},
		{"revoke best effort", (*Service).RevokeBestEffort},
		{"disconnect best effort", (*Service).DisconnectBestEffort},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newFakeStore()
			g := &fakeGoogle{}
			svc := newTestService(t, store, nil, g)
			var revoked *oauth2.Token
			svc.provider.Revoke = func(_ context.Context, _ *http.Client, tok *oauth2.Token) error {
				revoked = tok
				return nil
			}
			seedIntegration(t, svc, store, StatusActive)
			_, err := svc.Client(t.Context(), "user-1", "docs")
			require.NoError(t, err)

			require.NoError(t, tt.revoke(svc, t.Context(), "user-1", "docs"))

			require.NotNil(t, revoked, "the provider's revoke runs")
			require.Equal(t, "refresh-abc", revoked.RefreshToken)
			require.Equal(t, "access-xyz", revoked.AccessToken, "the cached access token is passed along")
			require.Empty(t, svc.tokens.entries, "the cache is dropped")
		})
	}
}

// A revoke racing refreshes that rotate the token revokes the token the store
// ends up with, and leaves the integration revoked. A provider that revokes by
// access token refreshes under the revoke's own lock, so it must not deadlock
// with concurrent AccessToken calls.
func TestRevoke_racingRotationRevokesTheStoredToken(t *testing.T) {
	tests := []struct {
		name        string
		needsAccess bool
		acquire     func(*Service) error
	}{
		{"client", false, func(s *Service) error { _, err := s.Client(t.Context(), "user-1", "docs"); return err }},
		{"access token, revoke by access token", true, func(s *Service) error { _, err := s.AccessToken(t.Context(), "user-1", "docs"); return err }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newFakeStore()
			g := &fakeGoogle{rotate: true}
			svc := newTestService(t, store, nil, g)
			svc.provider.RevokeNeedsAccess = tt.needsAccess
			var revoked *oauth2.Token
			svc.provider.Revoke = func(_ context.Context, _ *http.Client, tok *oauth2.Token) error {
				revoked = tok
				return nil
			}
			seedIntegration(t, svc, store, StatusActive)

			var wg sync.WaitGroup
			for range 5 {
				wg.Go(func() {
					if err := tt.acquire(svc); err != nil {
						assert.ErrorIs(t, err, ErrAccessRevoked)
					}
				})
			}
			wg.Go(func() { assert.NoError(t, svc.Revoke(t.Context(), "user-1", "docs")) })
			wg.Wait()

			ig, err := store.Integration(t.Context(), "user-1", "docs", "google")
			require.NoError(t, err)
			require.Equal(t, StatusRevoked, ig.Status)
			stored, err := svc.enc.decrypt(ig.RefreshTokenEnc)
			require.NoError(t, err)
			require.NotNil(t, revoked)
			require.Equal(t, string(stored), revoked.RefreshToken, "the revoked token is the one left in the store")
			require.Empty(t, svc.tokens.entries)
			require.Empty(t, svc.tokens.locks)
		})
	}
}

func TestYandexRevoke(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		wantErr bool
	}{
		{"revoked", http.StatusOK, `{"status":"ok"}`, false},
		{"token already invalid", http.StatusBadRequest, `{"error":"invalid_token"}`, false},
		{"grant without a device", http.StatusBadRequest, `{"error":"unsupported_token_type"}`, true},
		{"bad client", http.StatusUnauthorized, `{"error":"invalid_client"}`, true},
		{"server error", http.StatusInternalServerError, ``, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var form url.Values
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.NoError(t, r.ParseForm())
				form = r.PostForm
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			}))
			t.Cleanup(ts.Close)

			revoke := YandexRevoke(ts.URL+"/revoke_token", "ya-id", "ya-secret")
			err := revoke(t.Context(), ts.Client(), &oauth2.Token{AccessToken: "access-xyz", RefreshToken: "refresh-abc"})

			if tt.wantErr {
				require.Error(t, err)
				require.NotContains(t, err.Error(), "access-xyz", "the token never lands in an error")
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, url.Values{
				"access_token": {"access-xyz"}, "client_id": {"ya-id"}, "client_secret": {"ya-secret"},
			}, form, "the access token is revoked, never the refresh token")
		})
	}
}

// A provider that revokes by access token gets one refreshed under the revoke's
// lock when none is cached; a dead grant has nothing to revoke and is only
// marked locally.
func TestRevoke_needsAccessToken(t *testing.T) {
	tests := []struct {
		name          string
		cached        bool
		invalidGrant  bool
		wantRefreshed bool // the revoke itself refreshed
		wantRevoked   bool
	}{
		{"cached access token is used", true, false, false, true},
		{"no cached token refreshes first", false, false, true, true},
		{"dead grant skips the provider", false, true, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newFakeStore()
			g := &fakeGoogle{}
			svc := newTestService(t, store, nil, g)
			svc.provider.RevokeNeedsAccess = true
			var revoked *oauth2.Token
			svc.provider.Revoke = func(_ context.Context, _ *http.Client, tok *oauth2.Token) error {
				revoked = tok
				return nil
			}
			seedIntegration(t, svc, store, StatusActive)
			if tt.cached {
				_, err := svc.AccessToken(t.Context(), "user-1", "docs")
				require.NoError(t, err)
			}
			g.invalidGrant = tt.invalidGrant
			before := g.refreshes.Load()

			require.NoError(t, svc.Revoke(t.Context(), "user-1", "docs"))

			require.Equal(t, tt.wantRefreshed, g.refreshes.Load() > before)
			if tt.wantRevoked {
				require.NotNil(t, revoked)
				require.Equal(t, "access-xyz", revoked.AccessToken)
			} else {
				require.Nil(t, revoked)
			}
			ig, err := store.Integration(t.Context(), "user-1", "docs", "google")
			require.NoError(t, err)
			require.Equal(t, StatusRevoked, ig.Status)
			require.Empty(t, svc.tokens.entries)
			require.Empty(t, svc.tokens.locks, "the lock is taken once and released")
		})
	}
}

func TestRevoke_needsAccessTokenAfterDisconnect(t *testing.T) {
	store := newFakeStore()
	g := &fakeGoogle{}
	svc := newTestService(t, store, nil, g)
	svc.provider.RevokeNeedsAccess = true
	seedIntegration(t, svc, store, StatusDisconnected)
	_, err := svc.AccessToken(t.Context(), "user-1", "docs")
	require.ErrorIs(t, err, ErrAccessDisconnected)
	require.NoError(t, svc.RevokeBestEffort(t.Context(), "user-1", "docs"))
	require.EqualValues(t, 1, g.refreshes.Load())
	require.EqualValues(t, 1, g.revokes.Load())
	require.Empty(t, svc.tokens.entries)
	ig, err := store.Integration(t.Context(), "user-1", "docs", "google")
	require.NoError(t, err)
	require.Equal(t, StatusDisconnected, ig.Status)
}
