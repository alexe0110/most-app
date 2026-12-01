package oauth

import (
	"context"
	"net/http"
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
// ends up with, and leaves the integration revoked.
func TestRevoke_racingRotationRevokesTheStoredToken(t *testing.T) {
	store := newFakeStore()
	g := &fakeGoogle{rotate: true}
	svc := newTestService(t, store, nil, g)
	var revoked *oauth2.Token
	svc.provider.Revoke = func(_ context.Context, _ *http.Client, tok *oauth2.Token) error {
		revoked = tok
		return nil
	}
	seedIntegration(t, svc, store, StatusActive)

	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			_, err := svc.Client(t.Context(), "user-1", "docs")
			if err != nil {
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
}
