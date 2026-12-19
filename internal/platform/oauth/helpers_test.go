package oauth

import (
	"bytes"
	"context"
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

	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

func discardLog() *slog.Logger { return slog.New(slog.DiscardHandler) }

// fakeStore is an in-memory Store for unit tests. mu guards the maps for the
// calls under test; tests read and seed the maps directly between calls.
type fakeStore struct {
	mu           sync.Mutex
	states       map[string]State
	integrations map[string]Integration // keyed by userID|bot|provider
	replaces     int                    // ReplaceRefreshToken calls
	replaceErr   error                  // returned by ReplaceRefreshToken
}

func newFakeStore() *fakeStore {
	return &fakeStore{states: map[string]State{}, integrations: map[string]Integration{}}
}

func igKey(userID, bot, provider string) string { return userID + "|" + bot + "|" + provider }

func (f *fakeStore) SaveState(_ context.Context, s State) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.states[s.Value] = s
	return nil
}

func (f *fakeStore) ClaimState(_ context.Context, claim Claim) (State, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.states[claim.State]
	if !ok || s.Verifier == "" || s.Bot != claim.Bot || s.Provider != claim.Provider || !time.Now().Before(s.ExpiresAt) {
		return State{}, ErrStateNotFound
	}
	s.ClaimID = claim.Private
	f.states[s.Value] = State{Value: s.Value, ClaimID: s.ClaimID, UserID: s.UserID, Bot: s.Bot, Provider: s.Provider, ExpiresAt: s.ExpiresAt}
	return s, nil
}

func (f *fakeStore) DiscardClaim(_ context.Context, st State) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if current, ok := f.states[st.Value]; ok && current.ClaimID == st.ClaimID {
		delete(f.states, st.Value)
	}
	return nil
}

func (f *fakeStore) CancelState(_ context.Context, userID, bot, provider, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for key, st := range f.states {
		if CancellationID(key) == id && st.UserID == userID && st.Bot == bot && st.Provider == provider {
			delete(f.states, key)
		}
	}
	return nil
}

func (f *fakeStore) Finalize(_ context.Context, st State, enc []byte) (ConnectionResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	claim, ok := f.states[st.Value]
	if !ok || claim.ClaimID != st.ClaimID || claim.Verifier != "" || claim.UserID != st.UserID || claim.Bot != st.Bot || claim.Provider != st.Provider || !time.Now().Before(claim.ExpiresAt) {
		return ConnectionResult{}, ErrStateNotFound
	}
	delete(f.states, st.Value)
	for key, candidate := range f.states {
		if candidate.UserID == st.UserID && candidate.Bot == st.Bot && candidate.Provider == st.Provider && !candidate.ExpiresAt.After(claim.ExpiresAt) {
			delete(f.states, key)
		}
	}
	ig := Integration{RefreshTokenEnc: enc, Status: StatusActive}
	f.integrations[igKey(st.UserID, st.Bot, st.Provider)] = ig
	return ConnectionResult{GuardProvider: st.Provider, Guard: ig}, nil
}

func (f *fakeStore) RevokeMatching(_ context.Context, userID, bot, provider string, enc []byte) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := igKey(userID, bot, provider)
	ig, ok := f.integrations[key]
	if !ok || ig.Status != StatusActive || !bytes.Equal(ig.RefreshTokenEnc, enc) {
		return false, nil
	}
	ig.Status = StatusRevoked
	f.integrations[key] = ig
	return true, nil
}

func (f *fakeStore) setGoogleIntegration(enc []byte, status string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.integrations[igKey("user-1", "docs", "google")] = Integration{RefreshTokenEnc: enc, Status: status}
}

func (f *fakeStore) Integration(_ context.Context, userID, bot, provider string) (Integration, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ig, ok := f.integrations[igKey(userID, bot, provider)]
	if !ok {
		return Integration{}, ErrNoIntegration
	}
	return ig, nil
}

func (f *fakeStore) BeginDisconnect(_ context.Context, userID, bot, provider string) (Integration, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ig, ok := f.integrations[igKey(userID, bot, provider)]
	if !ok {
		f.disconnectLocked(userID, bot, provider)
		return Integration{}, ErrNoIntegration
	}
	return ig, nil
}

func (f *fakeStore) CompleteDisconnect(_ context.Context, userID, bot, provider string, expected Integration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	ig, ok := f.integrations[igKey(userID, bot, provider)]
	if !ok || ig.Status != expected.Status || !bytes.Equal(ig.RefreshTokenEnc, expected.RefreshTokenEnc) {
		return ErrDisconnectSuperseded
	}
	f.disconnectLocked(userID, bot, provider)
	return nil
}

func (f *fakeStore) disconnectLocked(userID, bot, provider string) {
	for k, st := range f.states {
		if st.UserID == userID && st.Bot == bot && st.Provider == provider {
			delete(f.states, k)
		}
	}
	key := igKey(userID, bot, provider)
	if ig, ok := f.integrations[key]; ok {
		ig.Status = StatusDisconnected
		f.integrations[key] = ig
	}
}
func (f *fakeStore) ReplaceRefreshToken(ctx context.Context, userID, bot, provider string, swap TokenSwap) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replaces++
	if f.replaceErr != nil {
		return f.replaceErr
	}
	if err := ctx.Err(); err != nil { // as a real database call would
		return err
	}
	ig, ok := f.integrations[igKey(userID, bot, provider)]
	if !ok || ig.Status != swap.Status || !bytes.Equal(ig.RefreshTokenEnc, swap.Old) {
		return nil
	}
	ig.RefreshTokenEnc = swap.New
	f.integrations[igKey(userID, bot, provider)] = ig
	return nil
}

// cancelOnClose cancels a ctx once the response body is closed: the token
// endpoint has answered and the client has read the answer.
type cancelOnClose struct {
	cancel context.CancelFunc
}

func (c cancelOnClose) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	resp.Body = closeHook{ReadCloser: resp.Body, cancel: c.cancel}
	return resp, nil
}

type closeHook struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (h closeHook) Close() error {
	err := h.ReadCloser.Close()
	h.cancel()
	return err
}

// fakeGoogle stands in for Google's token and revoke endpoints.
type fakeGoogle struct {
	invalidGrant bool // refresh returns invalid_grant
	// refreshStatus fails refresh with this non-JSON status (0 => served as usual).
	refreshStatus int
	omitRefresh   bool // the authorization_code exchange omits a refresh token
	revokeStatus  int  // status for /revoke (0 => 200)
	expiresIn     int  // access token lifetime in seconds (0 => 3600)
	rotate        bool // refresh returns a new refresh token, as Yandex may
	// onRefresh runs while a refresh request is in flight.
	onRefresh  func()
	onExchange func()

	exchanges atomic.Int32 // authorization_code requests served
	refreshes atomic.Int32 // refresh_token requests served
	revokes   atomic.Int32 // /revoke requests served
}

// The refresh tokens the fake hands out on a code exchange and on a rotating
// refresh; tests assert they never appear in storage unencrypted.
const (
	refreshPlaintext = "refresh-plaintext"
	rotatedPlaintext = "refresh-rotated"
)

func (f *fakeGoogle) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	switch {
	case strings.HasSuffix(r.URL.Path, "/token"):
		grant := r.FormValue("grant_type")
		switch grant {
		case "authorization_code":
			f.exchanges.Add(1)
			if f.onExchange != nil {
				f.onExchange()
			}
		case "refresh_token":
			f.refreshes.Add(1)
			if f.onRefresh != nil {
				f.onRefresh()
			}
		}
		if grant == "refresh_token" && f.refreshStatus != 0 {
			w.WriteHeader(f.refreshStatus)
			return
		}
		if grant == "refresh_token" && f.invalidGrant {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":"invalid_grant","error_description":"Token has been expired or revoked."}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		expiresIn := f.expiresIn
		if expiresIn == 0 {
			expiresIn = 3600
		}
		body := fmt.Sprintf(`{"access_token":"access-xyz","token_type":"Bearer","expires_in":%d`, expiresIn)
		if grant == "authorization_code" && !f.omitRefresh {
			body += `,"refresh_token":"` + refreshPlaintext + `"`
		}
		if grant == "refresh_token" && f.rotate {
			body += `,"refresh_token":"` + rotatedPlaintext + `"`
		}
		body += `}`
		_, _ = io.WriteString(w, body)
	case strings.HasSuffix(r.URL.Path, "/revoke"):
		f.revokes.Add(1)
		status := f.revokeStatus
		if status == 0 {
			status = http.StatusOK
		}
		w.WriteHeader(status)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// newTestService builds a Service pointed at a fake Google server.
func newTestService(t *testing.T, store Store, onConnected OnConnected, g *fakeGoogle) *Service {
	t.Helper()
	ts := httptest.NewServer(g)
	t.Cleanup(ts.Close)
	return newServiceAt(t, store, onConnected, ts.URL)
}

// newServiceAt builds a Service pointed at a fake Google already serving at
// baseURL, e.g. a second Service standing in for a restarted process.
func newServiceAt(t *testing.T, store Store, onConnected OnConnected, baseURL string) *Service {
	t.Helper()
	svc, err := New(Config{
		ClientID:     "client-id",
		ClientSecret: "client-secret",
		TokenEncKey:  keyB64(t, 0x09),
		PublicURL:    "https://most.example",
		Bot:          "docs", BotURL: "https://t.me/most_files_bot",
	}, fakeProvider(baseURL), store, onConnected, discardLog())
	require.NoError(t, err)
	return svc
}

// fakeProvider is Google pointed at a fake server at baseURL.
func fakeProvider(baseURL string) Provider {
	p := Google()
	p.Endpoint = oauth2.Endpoint{AuthURL: baseURL + "/auth", TokenURL: baseURL + "/token"}
	p.Revoke = GoogleRevoke(baseURL + "/revoke")
	return p
}

// doCallback runs the callback handler with the given raw query (leading "?").
func doCallback(t *testing.T, svc *Service, rawQuery string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, svc.CallbackPath()+rawQuery, nil)
	rec := httptest.NewRecorder()
	svc.Callback()(rec, req)
	return rec
}
