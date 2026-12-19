package oauth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

// seedIntegration stores an active integration with an encrypted refresh token.
func seedIntegration(t *testing.T, svc *Service, store *fakeStore, status string) {
	t.Helper()
	enc, err := svc.enc.encrypt([]byte("refresh-abc"))
	require.NoError(t, err)
	store.setGoogleIntegration(enc, status)
}

func TestClient_success(t *testing.T) {
	store := newFakeStore()
	svc := newTestService(t, store, nil, &fakeGoogle{})
	seedIntegration(t, svc, store, StatusActive)

	client, err := svc.Client(context.Background(), "user-1", "docs")
	require.NoError(t, err)
	require.NotNil(t, client)
}

func TestAccessToken(t *testing.T) {
	store := newFakeStore()
	svc := newTestService(t, store, nil, &fakeGoogle{})
	seedIntegration(t, svc, store, StatusActive)

	tok, err := svc.AccessToken(t.Context(), "user-1", "docs")
	require.NoError(t, err)
	require.Equal(t, "access-xyz", tok)

	seedIntegration(t, svc, store, StatusRevoked)
	_, err = svc.AccessToken(t.Context(), "user-1", "docs")
	require.ErrorIs(t, err, ErrAccessRevoked)
}

func TestClient_invalidGrantRevokes(t *testing.T) {
	store := newFakeStore()
	svc := newTestService(t, store, nil, &fakeGoogle{invalidGrant: true})
	seedIntegration(t, svc, store, StatusActive)

	_, err := svc.Client(context.Background(), "user-1", "docs")
	require.ErrorIs(t, err, ErrAccessRevoked)

	ig, err := store.Integration(context.Background(), "user-1", "docs", "google")
	require.NoError(t, err)
	require.Equal(t, StatusRevoked, ig.Status, "a rejected grant marks the integration revoked")
}

func TestClient_alreadyRevoked(t *testing.T) {
	store := newFakeStore()
	svc := newTestService(t, store, nil, &fakeGoogle{})
	seedIntegration(t, svc, store, StatusRevoked)

	_, err := svc.Client(context.Background(), "user-1", "docs")
	require.ErrorIs(t, err, ErrAccessRevoked, "a revoked integration short-circuits without hitting Google")
}

func TestClient_noIntegration(t *testing.T) {
	store := newFakeStore()
	svc := newTestService(t, store, nil, &fakeGoogle{})

	_, err := svc.Client(context.Background(), "user-1", "docs")
	require.ErrorIs(t, err, ErrNoIntegration)
}

func TestClient_alreadyDisconnected(t *testing.T) {
	store := newFakeStore()
	svc := newTestService(t, store, nil, &fakeGoogle{})
	seedIntegration(t, svc, store, StatusDisconnected)

	_, err := svc.Client(context.Background(), "user-1", "docs")
	require.ErrorIs(t, err, ErrAccessDisconnected)
	require.NotErrorIs(t, err, ErrAccessRevoked)
}

func TestConnected(t *testing.T) {
	tests := []struct {
		name   string
		status string // empty means no integration
		want   bool
	}{
		{name: "active", status: StatusActive, want: true},
		{name: "revoked", status: StatusRevoked, want: false},
		{name: "disconnected", status: StatusDisconnected, want: false},
		{name: "no integration", status: "", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newFakeStore()
			svc := newTestService(t, store, nil, &fakeGoogle{})
			if tt.status != "" {
				seedIntegration(t, svc, store, tt.status)
			}

			got, err := svc.Connected(context.Background(), "user-1", "docs")
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

// hangingGoogle never answers, so only a client timeout can end a request.
func hangingGoogle(t *testing.T) *httptest.Server {
	t.Helper()
	release := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	t.Cleanup(func() { close(release); ts.Close() })
	return ts
}

func TestNew_defaultClientHasTimeout(t *testing.T) {
	svc := newTestService(t, newFakeStore(), nil, &fakeGoogle{})
	require.Equal(t, requestTimeout, svc.httpClient.Timeout)
}

func TestClient_hungTokenEndpointTimesOut(t *testing.T) {
	store := newFakeStore()
	svc := newTestService(t, store, nil, &fakeGoogle{})
	ts := hangingGoogle(t)
	svc.provider.Endpoint = oauth2.Endpoint{TokenURL: ts.URL}
	svc.httpClient = &http.Client{Timeout: 50 * time.Millisecond}
	seedIntegration(t, svc, store, StatusActive)

	start := time.Now()
	_, err := svc.Client(t.Context(), "user-1", "docs")

	require.Error(t, err)
	require.NotErrorIs(t, err, ErrAccessRevoked, "a timeout is not a revoked grant")
	require.Less(t, time.Since(start), 5*time.Second)
}

func TestClient_cache(t *testing.T) {
	tests := []struct {
		name          string
		expiresIn     int  // seconds; 0 => the fake's default hour
		reconnect     bool // store a new refresh-token ciphertext between the calls
		wantRefreshes int32
	}{
		{name: "second call hits the cache", wantRefreshes: 1},
		{name: "token inside the expiry leeway is not cached", expiresIn: 30, wantRefreshes: 2},
		{name: "reconnect misses the cache", reconnect: true, wantRefreshes: 2},
		{name: "token without expiry is not cached", expiresIn: -1, wantRefreshes: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newFakeStore()
			g := &fakeGoogle{expiresIn: tt.expiresIn}
			svc := newTestService(t, store, nil, g)
			seedIntegration(t, svc, store, StatusActive)

			_, err := svc.Client(t.Context(), "user-1", "docs")
			require.NoError(t, err)
			if tt.reconnect {
				seedIntegration(t, svc, store, StatusActive)
			}
			_, err = svc.Client(t.Context(), "user-1", "docs")
			require.NoError(t, err)

			require.Equal(t, tt.wantRefreshes, g.refreshes.Load())
		})
	}
}

func TestClient_cacheStillChecksStatus(t *testing.T) {
	store := newFakeStore()
	svc := newTestService(t, store, nil, &fakeGoogle{})
	seedIntegration(t, svc, store, StatusActive)
	_, err := svc.Client(t.Context(), "user-1", "docs")
	require.NoError(t, err)

	ig, err := store.BeginDisconnect(t.Context(), "user-1", "docs", "google")
	require.NoError(t, err)
	require.NoError(t, store.CompleteDisconnect(t.Context(), "user-1", "docs", "google", ig))

	_, err = svc.Client(t.Context(), "user-1", "docs")
	require.ErrorIs(t, err, ErrAccessDisconnected, "a cached token does not outlive a disconnect")
}

func TestClient_parallelCallsShareOneRefresh(t *testing.T) {
	store := newFakeStore()
	g := &fakeGoogle{}
	svc := newTestService(t, store, nil, g)
	seedIntegration(t, svc, store, StatusActive)

	const n = 10
	errs := make(chan error, n)
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			_, err := svc.Client(t.Context(), "user-1", "docs")
			errs <- err
		})
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		require.NoError(t, err)
	}
	require.Equal(t, int32(1), g.refreshes.Load())
	require.Empty(t, svc.tokens.locks, "per-user locks are released")
}

// A token that expires during the client's life is refreshed through the same
// cached path, and the request carries the fresh one.
func TestClient_refreshesMidLife(t *testing.T) {
	store := newFakeStore()
	g := &fakeGoogle{expiresIn: 5} // inside oauth2's own expiry delta: stale at once
	svc := newTestService(t, store, nil, g)
	seedIntegration(t, svc, store, StatusActive)
	var auth string
	api := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
	}))
	t.Cleanup(api.Close)

	client, err := svc.Client(t.Context(), "user-1", "docs")
	require.NoError(t, err)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, api.URL, nil)
	require.NoError(t, err)
	resp, err := client.Do(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	require.Equal(t, int32(2), g.refreshes.Load())
	require.Equal(t, "Bearer access-xyz", auth)
}

func TestClient_refreshTokenRotation(t *testing.T) {
	tests := []struct {
		name          string
		rotate        bool
		reconnect     bool  // a reconnect lands while the refresh is in flight
		replaceErr    error // the store fails the swap
		cancelCtx     bool  // the caller's ctx ends once the token endpoint answered
		calls         int   // Client calls in a row
		wantRefresh   string
		wantReplaces  int
		wantRefreshes int32
	}{
		{name: "google keeps its refresh token", calls: 2, wantRefresh: "refresh-abc", wantReplaces: 0, wantRefreshes: 1},
		{name: "rotated token is stored encrypted and cached", rotate: true, calls: 2, wantRefresh: rotatedPlaintext, wantReplaces: 1, wantRefreshes: 1},
		{name: "lost race keeps the reconnect", rotate: true, reconnect: true, calls: 1, wantRefresh: "refresh-new", wantReplaces: 1, wantRefreshes: 1},
		{name: "store failure keeps the old token", rotate: true, replaceErr: errors.New("db down"), calls: 2, wantRefresh: "refresh-abc", wantReplaces: 1, wantRefreshes: 1},
		{name: "rotation outlives the caller's ctx", rotate: true, cancelCtx: true, calls: 1, wantRefresh: rotatedPlaintext, wantReplaces: 1, wantRefreshes: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newFakeStore()
			store.replaceErr = tt.replaceErr
			g := &fakeGoogle{rotate: tt.rotate}
			svc := newTestService(t, store, nil, g)
			seedIntegration(t, svc, store, StatusActive)
			seeded := store.integrations[igKey("user-1", "docs", "google")]
			seeded.AccountKey, seeded.Generation = "key-a", 7
			store.integrations[igKey("user-1", "docs", "google")] = seeded
			if tt.reconnect {
				g.onRefresh = func() {
					enc, err := svc.enc.encrypt([]byte("refresh-new"))
					assert.NoError(t, err)
					store.setGoogleIntegration(enc, StatusActive)
				}
			}

			ctx := t.Context()
			if tt.cancelCtx {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				svc.httpClient = &http.Client{Transport: cancelOnClose{cancel: cancel}, Timeout: requestTimeout}
			}

			for range tt.calls {
				_, err := svc.Client(ctx, "user-1", "docs")
				if tt.reconnect {
					require.ErrorIs(t, err, ErrAccessDisconnected)
				} else {
					require.NoError(t, err)
				}
			}

			ig, err := store.Integration(t.Context(), "user-1", "docs", "google")
			require.NoError(t, err)
			require.NotContains(t, string(ig.RefreshTokenEnc), rotatedPlaintext)
			got, err := svc.enc.decrypt(ig.RefreshTokenEnc)
			require.NoError(t, err)
			require.Equal(t, tt.wantRefresh, string(got))
			require.Equal(t, tt.wantReplaces, store.replaces)
			require.Equal(t, tt.wantRefreshes, g.refreshes.Load())
			if !tt.reconnect {
				require.Equal(t, "key-a", ig.AccountKey, "a rotation keeps the account")
				require.Equal(t, int64(7), ig.Generation, "a rotation keeps the generation")
			}
		})
	}
}

func TestClient_invalidGrantAfterReconnectDropsCache(t *testing.T) {
	store := newFakeStore()
	g := &fakeGoogle{}
	svc := newTestService(t, store, nil, g)
	seedIntegration(t, svc, store, StatusActive)
	_, err := svc.Client(t.Context(), "user-1", "docs")
	require.NoError(t, err)
	require.NotEmpty(t, svc.tokens.entries)

	seedIntegration(t, svc, store, StatusActive) // reconnect: the cached token no longer matches
	g.invalidGrant = true
	_, err = svc.Client(t.Context(), "user-1", "docs")

	require.ErrorIs(t, err, ErrAccessRevoked)
	require.Empty(t, svc.tokens.entries, "a dead grant leaves no cached token")
	require.Empty(t, svc.tokens.locks)
}

func TestClient_staleInvalidGrantKeepsNewerConnection(t *testing.T) {
	store := newFakeStore()
	hookDone := make(chan struct{}, 1)
	svc := newTestService(t, store, nil, &fakeGoogle{invalidGrant: true, onRefresh: func() {
		store.setGoogleIntegration([]byte("new-encrypted"), StatusActive)
		// oauth2 may retry with a different client authentication style.
		select {
		case hookDone <- struct{}{}:
		default:
		}
	}})
	seedIntegration(t, svc, store, StatusActive)
	_, err := svc.AccessToken(t.Context(), "user-1", "docs")
	require.ErrorIs(t, err, ErrAccessDisconnected)
	select {
	case <-hookDone:
	default:
		t.Fatal("provider refresh hook was not called")
	}
	ig, err := store.Integration(t.Context(), "user-1", "docs", "google")
	require.NoError(t, err)
	require.Equal(t, StatusActive, ig.Status)
	require.Equal(t, []byte("new-encrypted"), ig.RefreshTokenEnc)
	require.Empty(t, svc.tokens.entries)
}

func TestClient_cancelledContextFailsWithoutRevoking(t *testing.T) {
	store := newFakeStore()
	svc := newTestService(t, store, nil, &fakeGoogle{})
	seedIntegration(t, svc, store, StatusActive)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := svc.Client(ctx, "user-1", "docs")

	require.Error(t, err)
	require.NotErrorIs(t, err, ErrAccessRevoked)
	ig, err := store.Integration(t.Context(), "user-1", "docs", "google")
	require.NoError(t, err)
	require.Equal(t, StatusActive, ig.Status, "a cancelled request is not a revoked grant")
	require.Empty(t, svc.tokens.locks)
}

func TestClient_parallelCallsRotateOnce(t *testing.T) {
	store := newFakeStore()
	g := &fakeGoogle{rotate: true}
	svc := newTestService(t, store, nil, g)
	seedIntegration(t, svc, store, StatusActive)

	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			_, err := svc.Client(t.Context(), "user-1", "docs")
			assert.NoError(t, err)
		})
	}
	wg.Wait()

	require.Equal(t, int32(1), g.refreshes.Load(), "later callers reuse the token cached under the rotated ciphertext")
	require.Equal(t, 1, store.replaces)
	require.Empty(t, svc.tokens.locks)
}
