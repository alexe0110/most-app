// Package oauth runs an OAuth flow for one provider per Service (Google or
// Yandex, see Provider): build the consent URL (one-time state + PKCE), handle the
// callback, store an encrypted refresh token, and hand out authenticated HTTP
// clients. Storage is via the Store port, which a
// bot's postgres adapter implements, so platform never imports a bot.
package oauth

import (
	"context"
	"crypto/rand"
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
	TokenEncKey  string // base64-encoded 32-byte key for refresh-token encryption
	PublicURL    string // base URL; the callback redirect URI is derived from it
	BotURL       string // t.me deep link the user is sent back to after consent
}

// Service runs the OAuth flow. Construct it with New.
type Service struct {
	clientID     string
	clientSecret string
	publicURL    string
	botURL       string
	store        Store
	onConnected  OnConnected
	enc          *encryptor
	log          *slog.Logger
	provider     Provider
	httpClient   *http.Client
	tokens       *tokenCache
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
	enc, err := newEncryptor(cfg.TokenEncKey)
	if err != nil {
		return nil, fmt.Errorf("token cipher: %w", err)
	}
	s := &Service{
		clientID:     cfg.ClientID,
		clientSecret: cfg.ClientSecret,
		publicURL:    strings.TrimRight(cfg.PublicURL, "/"),
		botURL:       cfg.BotURL,
		store:        store,
		onConnected:  onConnected,
		enc:          enc,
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

// Connected reports whether the user has an active (non-revoked) integration.
func (s *Service) Connected(ctx context.Context, userID, bot string) (bool, error) {
	ig, err := s.store.Integration(ctx, userID, bot, s.provider.Name)
	if errors.Is(err, ErrNoIntegration) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return ig.Status == StatusActive, nil
}

// randomToken returns n cryptographically random bytes, URL-safe base64 encoded.
func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
