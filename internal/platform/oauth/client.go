package oauth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"golang.org/x/oauth2"
)

// Client returns an *http.Client that authenticates as the user and refreshes
// the access token automatically. A revoked grant surfaces as ErrAccessRevoked.
// The first token comes from the cache or a refresh made now, so a revoked
// grant is detected here rather than mid-request; later refreshes take the same
// cached, per-user serialized path. The client has no timeout of its own: how
// long a request may take is up to the caller.
func (s *Service) Client(ctx context.Context, userID, bot string) (*http.Client, error) {
	tok, err := s.token(ctx, userID, bot, "")
	if err != nil {
		return nil, err
	}
	return &http.Client{Transport: &userTransport{ctx: ctx, s: s, userID: userID, bot: bot, tok: tok}}, nil
}

// token returns a live access token for the user: a cached one minted from the
// stored refresh token, or a fresh refresh. The status is read on every call,
// under the per-user lock so parallel callers share one refresh. On
// invalid_grant the integration is marked revoked and ErrAccessRevoked is
// returned. A refresh also fills in an unknown account where the provider's
// lookup is not optional. rejected is an access token the provider has just
// refused ("" for none): it is not handed out again, while a token another
// caller got since is.
func (s *Service) token(ctx context.Context, userID, bot, rejected string) (*oauth2.Token, error) {
	ctx, release, err := s.lockGrant(ctx, userID, bot)
	if err != nil {
		return nil, fmt.Errorf("lock grant: %w", err)
	}
	defer release()
	key := tokenKey(userID, bot)
	unlock, err := s.tokens.lock(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("wait for token refresh: %w", err)
	}
	defer unlock()

	ig, err := s.store.Integration(ctx, userID, bot, s.provider.Name)
	if err != nil {
		return nil, err
	}
	if err := checkGeneration(ctx, ig); err != nil {
		return nil, err
	}
	switch ig.Status {
	case StatusRevoked:
		return nil, ErrAccessRevoked
	case StatusDisconnected:
		return nil, ErrAccessDisconnected
	}
	if rejected != "" {
		s.tokens.forget(key, rejected)
	}
	if tok, ok := s.tokens.get(key, ig.RefreshTokenEnc, time.Now()); ok {
		if err := checkAccount(ctx, ig); err != nil {
			return nil, err
		}
		return tok, nil
	}

	tok, enc, err := s.refreshLocked(ctx, userID, bot, ig, false)
	if isInvalidGrant(err) {
		matched, uErr := s.store.RevokeMatching(ctx, userID, bot, s.provider.Name, ig.RefreshTokenEnc)
		if uErr != nil {
			return nil, fmt.Errorf("mark integration revoked: %w", uErr)
		}
		if !matched {
			return nil, ErrAccessDisconnected
		}
		return nil, ErrAccessRevoked
	}
	if err != nil {
		return nil, err
	}
	// A rotation keeps the grant, its account and generation: expect the
	// token now stored.
	ig.RefreshTokenEnc = enc
	s.fillAccount(ctx, userID, bot, ig, tok)
	if _, guarded := ctx.Value(connectionExpectationKey{}).(connectionExpectation); guarded {
		current, err := s.store.Integration(ctx, userID, bot, s.provider.Name)
		if err != nil {
			return nil, err
		}
		if current.Status != StatusActive {
			return nil, ErrBindingChanged
		}
		if err := checkAccount(ctx, current); err != nil {
			return nil, err
		}
	}
	return tok, nil
}

// AccessToken returns a live access token for the user, for a client that
// sets the Authorization header itself (Yandex Disk's "OAuth <token>"). Errors
// are as for Client.
func (s *Service) AccessToken(ctx context.Context, userID, bot string) (string, error) {
	return s.RenewAccessToken(ctx, userID, bot, "") // nothing was refused yet
}

// RenewAccessToken is AccessToken after the provider refused the token
// rejected: a provider may withdraw one before its expiry.
func (s *Service) RenewAccessToken(ctx context.Context, userID, bot, rejected string) (string, error) {
	tok, err := s.token(ctx, userID, bot, rejected)
	if err != nil {
		return "", err
	}
	return tok.AccessToken, nil
}

// refreshLocked mints an access token from ig's refresh token, stores a
// rotated refresh token and caches the result. The caller holds the per-user
// lock. On invalid_grant it drops the cache and returns the oauth2 error
// (isInvalidGrant); what that means is the caller's call.
func (s *Service) refreshLocked(ctx context.Context, userID, bot string, ig Integration, forRevoke bool) (*oauth2.Token, []byte, error) {
	key := tokenKey(userID, bot)
	refresh, err := s.enc.decrypt(ig.RefreshTokenEnc)
	if err != nil {
		return nil, ig.RefreshTokenEnc, fmt.Errorf("decrypt refresh token: %w", err)
	}
	tok, err := s.config().TokenSource(s.tokenCtx(ctx), &oauth2.Token{RefreshToken: string(refresh)}).Token()
	if err != nil {
		if isInvalidGrant(err) {
			s.tokens.drop(key)
		}
		return nil, ig.RefreshTokenEnc, fmt.Errorf("refresh access token: %w", providerError{err})
	}
	cacheEnc := ig.RefreshTokenEnc
	if tok.RefreshToken != "" && tok.RefreshToken != string(refresh) {
		cacheEnc = s.rotate(ctx, userID, bot, ig, tok.RefreshToken)
	}
	// Rotation may have lost a race, and an account deletion may have
	// committed during HTTP. Never return or cache those obsolete tokens.
	// Like the rotation write, this read must finish even when the caller
	// cancels as the provider returns a replacement refresh token.
	checkCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), requestTimeout)
	defer cancel()
	current, err := s.store.Integration(checkCtx, userID, bot, s.provider.Name)
	if errors.Is(err, ErrNoIntegration) || (err == nil && (current.Generation != ig.Generation || current.Status != ig.Status || !bytes.Equal(current.RefreshTokenEnc, cacheEnc))) {
		s.tokens.drop(key)
		return nil, ig.RefreshTokenEnc, ErrAccessDisconnected
	}
	if err != nil {
		return nil, ig.RefreshTokenEnc, fmt.Errorf("check refreshed integration: %w", err)
	}
	if !forRevoke {
		s.tokens.put(key, cacheEnc, tok, time.Now())
	}
	return tok, cacheEnc, nil
}

// rotate stores a refresh token the provider rotated and returns the ciphertext
// the access token should be cached under. oauth2 hands back the old refresh
// token when the provider sends none, so a non-rotating provider (Google)
// never gets here. A failure is logged, not returned: the access token is
// already in hand, and the old refresh token stays in the store.
func (s *Service) rotate(ctx context.Context, userID, bot string, ig Integration, newRefresh string) []byte {
	newEnc, err := s.enc.encrypt([]byte(newRefresh))
	if err != nil {
		s.log.ErrorContext(ctx, "encrypt rotated refresh token", "err", err, "user_id", userID)
		return ig.RefreshTokenEnc
	}
	// The provider may have already invalidated the old token, so a rotation
	// it handed out must reach the store even if the caller's ctx ends right
	// now (a job cancelled mid-refresh); the write keeps its own bound.
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), requestTimeout)
	defer cancel()
	swap := TokenSwap{Old: ig.RefreshTokenEnc, New: newEnc, Status: ig.Status}
	if err := s.store.ReplaceRefreshToken(wctx, userID, bot, s.provider.Name, swap); err != nil {
		s.log.ErrorContext(ctx, "store rotated refresh token failed", "user_id", userID)
		return ig.RefreshTokenEnc
	}
	return newEnc
}

// isInvalidGrant reports whether err is the provider's "invalid_grant" response,
// meaning the refresh token is no longer valid.
func isInvalidGrant(err error) bool {
	var re *oauth2.RetrieveError
	if errors.As(err, &re) {
		return re.ErrorCode == "invalid_grant"
	}
	return false
}

// providerError preserves the cause for classification without exposing a
// provider response body or request details to application logs.
type providerError struct{ cause error }

func (e providerError) Error() string { return "oauth provider request failed" }
func (e providerError) Unwrap() error { return e.cause }

// connectionExpectation is request-scoped authorization for cloud operations.
type connectionExpectation struct {
	generation int64
}

type connectionExpectationKey struct{}

// WithGeneration constrains token acquisition to the connection a cloud
// operation started with. It also requires a verified account before use.
func WithGeneration(ctx context.Context, generation int64) context.Context {
	return context.WithValue(ctx, connectionExpectationKey{}, connectionExpectation{generation: generation})
}

func checkGeneration(ctx context.Context, ig Integration) error {
	expected, ok := ctx.Value(connectionExpectationKey{}).(connectionExpectation)
	if ok && expected.generation != ig.Generation {
		return ErrBindingChanged
	}
	return nil
}

func checkAccount(ctx context.Context, ig Integration) error {
	if err := checkGeneration(ctx, ig); err != nil {
		return err
	}
	if _, ok := ctx.Value(connectionExpectationKey{}).(connectionExpectation); ok && ig.AccountKey == "" {
		return ErrAccountUnknown
	}
	return nil
}
