package oauth

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// apiCall is one request an API double received.
type apiCall struct{ auth, body string }

// tokenAPI accepts any token but the refused ones and records every call.
type tokenAPI struct {
	refuse map[string]bool // Authorization values answered with 401
	calls  []apiCall
	mu     sync.Mutex // guards calls
}

func (a *tokenAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	auth := r.Header.Get("Authorization")
	a.mu.Lock()
	a.calls = append(a.calls, apiCall{auth, string(body)})
	a.mu.Unlock()
	if a.refuse[auth] {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	_, _ = io.WriteString(w, "ok")
}

// change edits the stored Google connection of user-1.
func (f *fakeStore) change(edit func(*Integration)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := igKey("user-1", "docs", "google")
	ig := f.integrations[key]
	edit(&ig)
	f.integrations[key] = ig
}

// A token refused before its expiry is replaced once; what the provider says to
// the new one is final.
func TestClient_refusedToken(t *testing.T) {
	const first, second = "Bearer access-1", "Bearer access-2"
	tests := []struct {
		name          string
		refuse        []string
		body          io.Reader
		before        func(t *testing.T, svc *Service, store *fakeStore, g *fakeGoogle) // after the client is made
		wantErr       error
		wantStatus    int
		wantCalls     []apiCall
		wantRefreshes int32 // checked only without wantErr
	}{
		{name: "accepted", wantStatus: 200, wantCalls: []apiCall{{first, ""}}, wantRefreshes: 1},
		{name: "refused once", refuse: []string{first}, wantStatus: 200, wantCalls: []apiCall{{first, ""}, {second, ""}}, wantRefreshes: 2},
		{name: "refused twice", refuse: []string{first, second}, wantStatus: 401, wantCalls: []apiCall{{first, ""}, {second, ""}}, wantRefreshes: 2},
		{name: "the body is sent again whole", refuse: []string{first}, body: strings.NewReader("file"), wantStatus: 200,
			wantCalls: []apiCall{{first, "file"}, {second, "file"}}, wantRefreshes: 2},
		{name: "a body that is gone is not sent again", refuse: []string{first}, body: io.MultiReader(strings.NewReader("file")), wantStatus: 401,
			wantCalls: []apiCall{{first, "file"}}, wantRefreshes: 1},
		{name: "a token another caller got is used", refuse: []string{first}, wantStatus: 200,
			before: func(t *testing.T, svc *Service, _ *fakeStore, _ *fakeGoogle) {
				tok, err := svc.RenewAccessToken(t.Context(), "user-1", "docs", "access-1")
				require.NoError(t, err)
				require.Equal(t, "access-2", tok)
			},
			wantCalls: []apiCall{{first, ""}, {second, ""}}, wantRefreshes: 2},
		{name: "grant is gone", refuse: []string{first},
			before:  func(_ *testing.T, _ *Service, _ *fakeStore, g *fakeGoogle) { g.invalidGrant = true },
			wantErr: ErrAccessRevoked, wantCalls: []apiCall{{first, ""}}},
		{name: "disconnected meanwhile", refuse: []string{first},
			before: func(_ *testing.T, _ *Service, store *fakeStore, _ *fakeGoogle) {
				store.change(func(ig *Integration) { ig.Status = StatusDisconnected })
			},
			wantErr: ErrAccessDisconnected, wantCalls: []apiCall{{first, ""}}},
		{name: "new consent meanwhile", refuse: []string{first},
			before: func(_ *testing.T, _ *Service, store *fakeStore, _ *fakeGoogle) {
				store.change(func(ig *Integration) { ig.Generation++ })
			},
			wantErr: ErrBindingChanged, wantCalls: []apiCall{{first, ""}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newFakeStore()
			g := &fakeGoogle{numbered: true}
			svc := newTestService(t, store, nil, g)
			seedIntegration(t, svc, store, StatusActive)
			store.change(func(ig *Integration) { ig.AccountKey, ig.Generation = "key-a", 7 })
			api := &tokenAPI{refuse: map[string]bool{}}
			for _, auth := range tt.refuse {
				api.refuse[auth] = true
			}
			server := httptest.NewServer(api)
			t.Cleanup(server.Close)

			client, err := svc.Client(WithGeneration(t.Context(), 7), "user-1", "docs")
			require.NoError(t, err)
			if tt.before != nil {
				tt.before(t, svc, store, g)
			}
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL, tt.body)
			require.NoError(t, err)
			resp, err := client.Do(req)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				require.NotContains(t, err.Error(), "access-", "a token never gets into an error")
			} else {
				require.NoError(t, err)
				require.NoError(t, resp.Body.Close())
				require.Equal(t, tt.wantStatus, resp.StatusCode)
				require.Equal(t, tt.wantRefreshes, g.refreshes.Load())
			}
			require.Equal(t, tt.wantCalls, api.calls)
			require.Empty(t, req.Header, "the caller's request is left as it was")
		})
	}
}

// A refresh that fails for the moment is not a lost grant.
func TestClient_refusedTokenWithRefreshDown(t *testing.T) {
	store := newFakeStore()
	g := &fakeGoogle{numbered: true}
	svc := newTestService(t, store, nil, g)
	seedIntegration(t, svc, store, StatusActive)
	api := &tokenAPI{refuse: map[string]bool{"Bearer access-1": true}}
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	client, err := svc.Client(context.Background(), "user-1", "docs")
	require.NoError(t, err)
	g.refreshStatus = http.StatusServiceUnavailable

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL, nil)
	require.NoError(t, err)
	resp, err := client.Do(req)
	if resp != nil {
		_ = resp.Body.Close()
	}

	require.Error(t, err)
	require.NotErrorIs(t, err, ErrAccessRevoked)
	require.Equal(t, StatusActive, store.integrations[igKey("user-1", "docs", "google")].Status)
	require.Len(t, api.calls, 1)
}

// Requests in flight together whose token is refused share one new one.
func TestClient_refusedTokenConcurrently(t *testing.T) {
	store := newFakeStore()
	g := &fakeGoogle{numbered: true}
	svc := newTestService(t, store, nil, g)
	seedIntegration(t, svc, store, StatusActive)
	api := &tokenAPI{refuse: map[string]bool{"Bearer access-1": true}}
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	client, err := svc.Client(t.Context(), "user-1", "docs")
	require.NoError(t, err)

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL, strings.NewReader("file"))
			if !assert.NoError(t, err) {
				return
			}
			resp, err := client.Do(req)
			if assert.NoError(t, err) {
				assert.NoError(t, resp.Body.Close())
				assert.Equal(t, http.StatusOK, resp.StatusCode)
			}
		})
	}
	wg.Wait()

	require.Equal(t, int32(2), g.refreshes.Load())
	for _, c := range api.calls {
		require.Equal(t, "file", c.body)
	}
}

// A request canceled while it is being refused is not sent again.
func TestClient_refusedTokenOfCanceledRequest(t *testing.T) {
	store := newFakeStore()
	g := &fakeGoogle{numbered: true}
	svc := newTestService(t, store, nil, g)
	seedIntegration(t, svc, store, StatusActive)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		cancel()
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(server.Close)
	client, err := svc.Client(t.Context(), "user-1", "docs")
	require.NoError(t, err)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
	require.NoError(t, err)
	resp, err := client.Do(req)
	if resp != nil {
		_ = resp.Body.Close()
	}

	if err != nil {
		require.ErrorIs(t, err, context.Canceled)
		require.NotContains(t, err.Error(), "access-")
	}
	require.Equal(t, int32(1), calls.Load())
}
