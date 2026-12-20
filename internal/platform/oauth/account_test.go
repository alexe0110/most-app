package oauth

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

func TestAccountKeyer_key(t *testing.T) {
	keys, err := newAccountKeyer(keyB64(t, 0x01))
	require.NoError(t, err)
	other, err := newAccountKeyer(keyB64(t, 0x02))
	require.NoError(t, err)
	base := keys.key("google", "123")

	tests := []struct {
		name string
		key  string
		same bool
	}{
		{"same account, same key", keys.key("google", "123"), true},
		{"another account", keys.key("google", "124"), false},
		{"same id at another provider", keys.key("yandex", "123"), false},
		{"provider and id do not run together", keys.key("google1", "23"), false},
		{"another TOKEN_ENC_KEY", other.key("google", "123"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.same, tt.key == base)
		})
	}
	require.NotContains(t, base, "123", "the key is opaque")
	_, err = newAccountKeyer("not-base64!!!")
	require.Error(t, err)
}

func TestAdmit(t *testing.T) {
	tests := []struct {
		name    string
		stored  Integration
		account string
		want    Admission
	}{
		{"no integration yet", Integration{}, "a", Admission{}},
		{"same account, active", Integration{Status: StatusActive, AccountKey: "a"}, "a", Admission{}},
		{"other account, active", Integration{Status: StatusActive, AccountKey: "a"}, "b", Admission{OtherAccount: true}},
		{"other account, revoked", Integration{Status: StatusRevoked, AccountKey: "a"}, "b", Admission{AccountChanged: true}},
		{"other account, disconnected", Integration{Status: StatusDisconnected, AccountKey: "a"}, "b", Admission{AccountChanged: true}},
		{"stored account unknown", Integration{Status: StatusActive}, "b", Admission{OtherAccount: true}},
		{"new account unknown", Integration{Status: StatusActive, AccountKey: "a"}, "", Admission{OtherAccount: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, Admit(tt.stored, tt.account))
		})
	}
}

// The lookups send the access token the provider expects, read only the
// account id and keep the provider's answer out of the error.
func TestSubject(t *testing.T) {
	tests := []struct {
		name       string
		subject    func(string) SubjectFunc
		path, auth string
		status     int
		body       string
		want       string
		wantErr    bool
	}{
		{"google permissionId", GoogleSubject, "/about", "Bearer tok", 200, `{"user":{"permissionId":"p1","emailAddress":"a@example.com"}}`, "p1", false},
		{"yandex id", YandexSubject, "/info", "OAuth tok", 200, `{"id":"1000034426","login":"ivan","psuid":"1.x"}`, "1000034426", false},
		{"google rejects the token", GoogleSubject, "/about", "Bearer tok", 401, `{"error":"secret detail"}`, "", true},
		{"yandex rejects the token", YandexSubject, "/info", "OAuth tok", 403, `{"error":"secret detail"}`, "", true},
		{"unreadable answer", YandexSubject, "/info", "OAuth tok", 200, `secret detail`, "", true},
		{"answer beyond the cap", YandexSubject, "/info", "OAuth tok", 200, `{"login":"` + strings.Repeat("x", maxSubjectBody) + `","id":"1"}`, "", true},
		{"no id in the answer", GoogleSubject, "/about", "Bearer tok", 200, `{"user":{}}`, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotAuth string
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotAuth = r.Header.Get("Authorization")
				w.WriteHeader(tt.status)
				_, _ = fmt.Fprint(w, tt.body)
			}))
			t.Cleanup(ts.Close)

			got, err := tt.subject(ts.URL+tt.path)(t.Context(), ts.Client(), &oauth2.Token{AccessToken: "tok"})

			require.Equal(t, tt.auth, gotAuth)
			require.Equal(t, tt.want, got)
			if !tt.wantErr {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			require.NotContains(t, err.Error(), "secret detail")
			require.NotContains(t, err.Error(), "tok")
		})
	}
}

func TestProviders_lookUpTheAccount(t *testing.T) {
	google, yandex := Google(), Yandex("id", "secret")
	require.NotNil(t, google.Subject)
	require.False(t, google.SubjectOptional, "a Google consent needs its account")
	require.NotNil(t, yandex.Subject)
	require.True(t, yandex.SubjectOptional, "the Yandex lookup is not verified live: it must not block a consent")
}

// seeded is an integration seeded before a consent; account is the subject
// whose key it holds ("" for an unknown account).
type seeded struct {
	status, account string
	generation      int64
}

// stored is what a consent must leave; fresh means it holds the new token.
type stored struct {
	status, account string
	generation      int64
	fresh           bool
}

// A consent by provider and account: Google refuses a consent whose account it
// cannot learn, Yandex connects it with an unknown account.
func TestCallback_accounts(t *testing.T) {
	both := []string{"google", "yandex"}
	tests := []struct {
		name          string
		providers     []string
		seed          *seeded
		subject       string // the account the provider answers with
		accountStatus int    // fails the lookup
		during        func(f *fakeStore, provider string)
		want          *stored // nil: no integration
		notice        string  // "", "connected", "other account"
		changed       bool
	}{
		{name: "first consent", providers: both, subject: "a",
			want: &stored{StatusActive, "a", 1, true}, notice: "connected"},
		{name: "same account again", providers: both, seed: &seeded{StatusActive, "a", 3}, subject: "a",
			want: &stored{StatusActive, "a", 4, true}, notice: "connected"},
		{name: "other account while active", providers: both, seed: &seeded{StatusActive, "a", 3}, subject: "b",
			want: &stored{StatusActive, "a", 3, false}, notice: "other account"},
		{name: "other account after a revoke", providers: both, seed: &seeded{StatusRevoked, "a", 3}, subject: "b",
			want: &stored{StatusActive, "b", 4, true}, notice: "connected", changed: true},
		{name: "other account after a disconnect", providers: both, seed: &seeded{StatusDisconnected, "a", 3}, subject: "b",
			want: &stored{StatusActive, "b", 4, true}, notice: "connected", changed: true},
		{name: "unknown legacy account", providers: both, seed: &seeded{StatusActive, "", 0}, subject: "b",
			want: &stored{StatusActive, "", 0, false}, notice: "other account"},
		{name: "google lookup fails", providers: []string{"google"}, seed: &seeded{StatusActive, "a", 3}, accountStatus: http.StatusInternalServerError,
			want: &stored{StatusActive, "a", 3, false}},
		{name: "yandex lookup fails", providers: []string{"yandex"}, seed: &seeded{StatusActive, "a", 3}, accountStatus: http.StatusInternalServerError,
			want: &stored{StatusActive, "a", 3, false}, notice: "other account"},
		{name: "cancelled during the lookup", providers: both, subject: "a",
			during: func(f *fakeStore, provider string) {
				_ = f.CancelState(context.Background(), "user-1", "docs", provider, CancellationID("st"))
			}},
		{name: "deleted during the lookup", providers: both, seed: &seeded{StatusActive, "a", 3}, subject: "a",
			during: func(f *fakeStore, _ string) {
				f.mu.Lock()
				defer f.mu.Unlock()
				clear(f.states)
				clear(f.integrations)
			}},
	}
	for _, tt := range tests {
		for _, provider := range tt.providers {
			t.Run(provider+"/"+tt.name, func(t *testing.T) {
				store := newFakeStore()
				var notices []Notice
				g := &fakeGoogle{subject: tt.subject, accountStatus: tt.accountStatus}
				svc := newProviderService(t, store, func(_ context.Context, n Notice) error {
					notices = append(notices, n)
					return nil
				}, g, provider)
				if tt.during != nil {
					g.onAccount = func() { tt.during(store, provider) }
				}
				key := func(subject string) string {
					if subject == "" {
						return ""
					}
					return svc.keys.key(provider, subject)
				}
				if tt.seed != nil {
					var enc []byte
					if tt.seed.status != StatusDisconnected {
						var err error
						enc, err = svc.enc.encrypt([]byte("refresh-abc"))
						require.NoError(t, err)
					}
					store.integrations[igKey("user-1", "docs", provider)] = Integration{
						RefreshTokenEnc: enc, Status: tt.seed.status, AccountKey: key(tt.seed.account), Generation: tt.seed.generation,
					}
				}
				st := validState("st")
				st.Provider = provider
				store.states["st"] = st

				doCallback(t, svc, "?code=auth-code&state=st")

				require.NotContains(t, store.states, "st", "the attempt is consumed")
				ig, ok := store.integrations[igKey("user-1", "docs", provider)]
				if tt.want == nil {
					require.False(t, ok, "nothing is stored")
				} else {
					require.True(t, ok)
					require.Equal(t, tt.want.status, ig.Status)
					require.Equal(t, key(tt.want.account), ig.AccountKey)
					require.Equal(t, tt.want.generation, ig.Generation)
					token, err := svc.enc.decrypt(ig.RefreshTokenEnc)
					require.NoError(t, err)
					require.Equal(t, tt.want.fresh, string(token) == refreshPlaintext)
				}
				if tt.notice == "" {
					require.Empty(t, notices)
					return
				}
				require.Len(t, notices, 1)
				n := notices[0]
				require.Equal(t, tt.notice == "other account", n.OtherAccount)
				require.Equal(t, n.OtherAccount, n.Busy, "another account is a refusal")
				require.Equal(t, provider, n.GuardProvider)
				require.Equal(t, tt.changed, n.AccountChanged)
			})
		}
	}
}

// Leaving account A for B and coming back reconnects A as a changed account
// each time, in a new generation.
func TestCallback_accountReturn(t *testing.T) {
	for _, provider := range []string{"google", "yandex"} {
		t.Run(provider, func(t *testing.T) {
			store := newFakeStore()
			var notices []Notice
			g := &fakeGoogle{}
			svc := newProviderService(t, store, func(_ context.Context, n Notice) error {
				notices = append(notices, n)
				return nil
			}, g, provider)

			for i, subject := range []string{"a", "b", "a"} {
				g.subject = subject
				st := validState(fmt.Sprint("st", i))
				st.Provider = provider
				store.states[st.Value] = st
				doCallback(t, svc, "?code=auth-code&state="+st.Value)

				ig := store.integrations[igKey("user-1", "docs", provider)]
				require.Equal(t, StatusActive, ig.Status)
				// A file owner's id hashes to the key of that owner's own consent.
				require.Equal(t, svc.AccountKeyOf(subject), ig.AccountKey)
				require.Equal(t, int64(i+1), ig.Generation)
				require.Len(t, notices, i+1)
				require.Equal(t, i > 0, notices[i].AccountChanged)
				require.False(t, notices[i].Busy)
				require.NoError(t, svc.DisconnectBestEffort(t.Context(), "user-1", "docs"))
			}
			require.Empty(t, svc.AccountKeyOf(""), "an unknown id names no account")
		})
	}
}

// A Google grant stored before accounts were known learns its account on the
// next token refresh, only while it is still the grant the lookup used. Yandex
// asks only at a consent.
func TestClient_fillsUnknownAccount(t *testing.T) {
	tests := []struct {
		name          string
		provider      string
		account       string // seeded account subject
		accountStatus int
		reconnect     bool // a new consent lands during the lookup
		want          string
		wantLookups   int32
	}{
		{name: "google learns it", provider: "google", want: "account-a", wantLookups: 1},
		{name: "yandex waits for the next consent", provider: "yandex"},
		{name: "a known account is not asked again", provider: "google", account: "account-b", want: "account-b"},
		{name: "a failed lookup keeps it unknown", provider: "google", accountStatus: http.StatusBadGateway, wantLookups: 1},
		{name: "a reconnect during the lookup is not labelled", provider: "google", reconnect: true, wantLookups: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newFakeStore()
			g := &fakeGoogle{accountStatus: tt.accountStatus}
			svc := newProviderService(t, store, nil, g, tt.provider)
			enc, err := svc.enc.encrypt([]byte("refresh-abc"))
			require.NoError(t, err)
			key := igKey("user-1", "docs", tt.provider)
			seed := Integration{RefreshTokenEnc: enc, Status: StatusActive, Generation: 2}
			if tt.account != "" {
				seed.AccountKey = svc.keys.key(tt.provider, tt.account)
			}
			store.integrations[key] = seed
			if tt.reconnect {
				g.onAccount = func() {
					store.mu.Lock()
					defer store.mu.Unlock()
					store.integrations[key] = Integration{RefreshTokenEnc: []byte("newer-grant"), Status: StatusActive, Generation: 3}
				}
			}

			calls := 2 // the second call is served from the cache
			if tt.reconnect {
				calls = 1 // the newer grant is not this test's to refresh
			}
			for range calls {
				_, err := svc.AccessToken(t.Context(), "user-1", "docs")
				require.NoError(t, err)
			}

			want := ""
			if tt.want != "" {
				want = svc.keys.key(tt.provider, tt.want)
			}
			require.Equal(t, want, store.integrations[key].AccountKey)
			require.Equal(t, tt.wantLookups, g.lookups.Load())
		})
	}
}
