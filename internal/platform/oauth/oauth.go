package oauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"golang.org/x/oauth2"
)

const (
	// requestTimeout bounds one call to the provider's token and revoke
	// endpoints: they answer in well under a second, and a hung one must not hold
	// a handler or a worker until its own deadline.
	requestTimeout = 10 * time.Second

	stateTTL   = 10 * time.Minute
	stateBytes = 32
)

// Integration statuses the Store persists. Exported so a Store can act on a
// status change (the bot's chosen cloud follows connect and disconnect).
const (
	StatusActive  = "active"
	StatusRevoked = "revoked"
	// StatusDisconnected marks an integration the user turned off themselves.
	StatusDisconnected = "disconnected"
)

// Config carries the OAuth settings resolved from the environment.
type Config struct {
	ClientID     string
	ClientSecret string
	TokenEncKey  string // base64-encoded 32-byte key: refresh-token encryption and account keys
	PublicURL    string // base URL; the callback redirect URI is derived from it
	Bot          string // bot that owns this callback
	BotURL       string // t.me deep link the user is sent back to after consent
}

// Service runs the OAuth flow. Construct it with New.
type Service struct {
	clientID     string
	clientSecret string
	publicURL    string
	botURL       string
	bot          string
	store        Store
	onConnected  OnConnected
	enc          *encryptor
	keys         accountKeyer
	log          *slog.Logger
	provider     Provider
	httpClient   *http.Client
	tokens       *tokenCache
	grantLocker  GrantLocker
}

// GrantLocker coordinates refresh, revoke and finalization across processes.
type GrantLocker interface {
	Acquire(context.Context, string) (context.Context, func(), error)
	AcquireWait(context.Context, string, time.Duration) (context.Context, func(), error)
}

// WithGrantLocker serializes token refresh for one grant across processes.
func WithGrantLocker(locker GrantLocker) Option {
	return func(s *Service) { s.grantLocker = locker }
}

// Option overrides a Service default.
type Option func(*Service)

// WithHTTPClient overrides the client used for token and revoke requests.
func WithHTTPClient(c *http.Client) Option { return func(s *Service) { s.httpClient = c } }

// New validates the config and builds the Service for provider p. onConnected
// may be nil.
func New(cfg Config, p Provider, store Store, onConnected OnConnected, log *slog.Logger, opts ...Option) (*Service, error) {
	if err := p.validate(); err != nil {
		return nil, err
	}
	if cfg.Bot == "" {
		return nil, errors.New("oauth: empty bot")
	}
	enc, err := newEncryptor(cfg.TokenEncKey)
	if err != nil {
		return nil, fmt.Errorf("token cipher: %w", err)
	}
	keys, err := newAccountKeyer(cfg.TokenEncKey)
	if err != nil {
		return nil, fmt.Errorf("account keys: %w", err)
	}
	s := &Service{
		clientID:     cfg.ClientID,
		clientSecret: cfg.ClientSecret,
		publicURL:    strings.TrimRight(cfg.PublicURL, "/"),
		botURL:       cfg.BotURL,
		bot:          cfg.Bot,
		store:        store,
		onConnected:  onConnected,
		enc:          enc,
		keys:         keys,
		log:          log,
		provider:     p,
		httpClient:   &http.Client{Timeout: requestTimeout},
		tokens:       newTokenCache(),
	}
	for _, o := range opts {
		o(s)
	}
	return s, nil
}

// CallbackPath is where the provider's OAuth redirect lands on the shared HTTP
// mux.
func (s *Service) CallbackPath() string { return s.provider.CallbackPath }

// tokenCtx makes the oauth2 library use the Service's client (with its timeout)
// for token exchange and refresh; otherwise it falls back to http.DefaultClient,
// which never times out.
func (s *Service) tokenCtx(ctx context.Context) context.Context {
	return context.WithValue(ctx, oauth2.HTTPClient, s.httpClient)
}

// config is the oauth2 config for the current request.
func (s *Service) config() *oauth2.Config {
	return &oauth2.Config{
		ClientID:     s.clientID,
		ClientSecret: s.clientSecret,
		Endpoint:     s.provider.Endpoint,
		RedirectURL:  s.publicURL + s.provider.CallbackPath,
		Scopes:       s.provider.Scopes,
	}
}

// AuthURL stores a one-time state with PKCE and returns the provider's consent
// URL, with the provider's extra and per-user parameters.
func (s *Service) AuthURL(ctx context.Context, userID, bot string) (string, error) {
	if bot != s.bot || bot == "" {
		return "", ErrStateNotFound
	}
	state, err := randomToken(stateBytes)
	if err != nil {
		return "", fmt.Errorf("generate state: %w", err)
	}
	verifier := oauth2.GenerateVerifier()

	if err := s.store.SaveState(ctx, State{
		Value:     state,
		UserID:    userID,
		Bot:       bot,
		Provider:  s.provider.Name,
		Verifier:  verifier,
		ExpiresAt: time.Now().Add(stateTTL),
	}); err != nil {
		return "", fmt.Errorf("save state: %w", err)
	}

	opts := make([]oauth2.AuthCodeOption, 0, len(s.provider.AuthParams)+2)
	for k, v := range s.provider.AuthParams {
		opts = append(opts, oauth2.SetAuthURLParam(k, v))
	}
	if s.provider.UserAuthParams != nil {
		for k, v := range s.provider.UserAuthParams(userID) {
			opts = append(opts, oauth2.SetAuthURLParam(k, v))
		}
	}
	opts = append(opts, oauth2.S256ChallengeOption(verifier))
	return s.config().AuthCodeURL(state, opts...), nil
}

// randomToken returns n cryptographically random bytes, URL-safe base64 encoded.
func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// CancellationID is the public state's one-way digest. It identifies a
// cancellation without giving Telegram a usable OAuth state.
func CancellationID(state string) string {
	if state == "" {
		return ""
	}
	digest := sha256.Sum256([]byte(state))
	return base64.RawURLEncoding.EncodeToString(digest[:])
}

// Cancel cancels only this user's attempt, including one exchanging a code.
// The exact provider is matched by the shared store even when its service is disabled.
func (s *Service) Cancel(ctx context.Context, userID, bot, provider, cancellationID string) error {
	if bot != s.bot || cancellationID == "" {
		return nil
	}
	return s.store.CancelState(ctx, userID, bot, provider, cancellationID)
}

// lockGrant obtains the cross-process lock before proceeding to the local token
// cache. The independent session makes token rotation atomic against another
// process's refresh attempt, without a database transaction during HTTP.
func (s *Service) lockGrant(ctx context.Context, userID, bot string) (context.Context, func(), error) {
	if s.grantLocker == nil {
		return ctx, func() {}, nil
	}
	return s.grantLocker.Acquire(ctx, "oauth:"+bot+":"+s.provider.Name+":"+userID)
}

// waitGrant is used for user actions that cannot be automatically retried
// with their original consent or disconnect request.
func (s *Service) waitGrant(ctx context.Context, userID, bot string) (context.Context, func(), error) {
	if s.grantLocker == nil {
		return ctx, func() {}, nil
	}
	return s.grantLocker.AcquireWait(ctx, "oauth:"+bot+":"+s.provider.Name+":"+userID, requestTimeout)
}
