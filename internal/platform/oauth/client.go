package oauth

import (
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
// cached, per-user serialized path.
func (s *Service) Client(ctx context.Context, userID, bot string) (*http.Client, error) {
	tok, err := s.token(ctx, userID, bot)
	if err != nil {
		return nil, err
	}
	src := userTokenSource{ctx: ctx, s: s, userID: userID, bot: bot}
	return oauth2.NewClient(ctx, oauth2.ReuseTokenSource(tok, src)), nil
}

// userTokenSource adapts Service.token to oauth2.TokenSource. It keeps ctx
// because Token takes none (the same as oauth2.Config.TokenSource does); it
// lives only as long as the client built for that ctx.
type userTokenSource struct {
	ctx         context.Context
	s           *Service
	userID, bot string
}

func (u userTokenSource) Token() (*oauth2.Token, error) { return u.s.token(u.ctx, u.userID, u.bot) }

// token returns a live access token for the user: a cached one minted from the
// stored refresh token, or a fresh refresh. The status is read on every call,
// under the per-user lock so parallel callers share one refresh. On
// invalid_grant the integration is marked revoked and ErrAccessRevoked is
// returned.
func (s *Service) token(ctx context.Context, userID, bot string) (*oauth2.Token, error) {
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
	switch ig.Status {
	case StatusRevoked:
		return nil, ErrAccessRevoked
	case StatusDisconnected:
		return nil, ErrAccessDisconnected
	}
	if tok, ok := s.tokens.get(key, ig.RefreshTokenEnc, time.Now()); ok {
		return tok, nil
	}

	tok, err := s.refreshLocked(ctx, userID, bot, ig)
	if isInvalidGrant(err) {
		if uErr := s.store.UpdateIntegrationStatus(ctx, userID, bot, s.provider.Name, StatusRevoked); uErr != nil {
			s.log.ErrorContext(ctx, "mark integration revoked", "err", uErr, "user_id", userID)
		}
		return nil, ErrAccessRevoked
	}
	return tok, err
}

// AccessToken returns a live access token for the user, for a client that
// sets the Authorization header itself (Yandex Disk's "OAuth <token>"). Errors
// are as for Client.
func (s *Service) AccessToken(ctx context.Context, userID, bot string) (string, error) {
	tok, err := s.token(ctx, userID, bot)
	if err != nil {
		return "", err
	}
	return tok.AccessToken, nil
}

// refreshLocked mints an access token from ig's refresh token, stores a
// rotated refresh token and caches the result. The caller holds the per-user
// lock. On invalid_grant it drops the cache and returns the oauth2 error
// (isInvalidGrant); what that means is the caller's call.
func (s *Service) refreshLocked(ctx context.Context, userID, bot string, ig Integration) (*oauth2.Token, error) {
	key := tokenKey(userID, bot)
	refresh, err := s.enc.decrypt(ig.RefreshTokenEnc)
	if err != nil {
		return nil, fmt.Errorf("decrypt refresh token: %w", err)
	}
	tok, err := s.config().TokenSource(s.tokenCtx(ctx), &oauth2.Token{RefreshToken: string(refresh)}).Token()
	if err != nil {
		if isInvalidGrant(err) {
			s.tokens.drop(key)
		}
		return nil, fmt.Errorf("refresh access token: %w", err)
	}
	cacheEnc := ig.RefreshTokenEnc
	if tok.RefreshToken != "" && tok.RefreshToken != string(refresh) {
		cacheEnc = s.rotate(ctx, userID, bot, ig.RefreshTokenEnc, tok.RefreshToken)
	}
	s.tokens.put(key, cacheEnc, tok, time.Now())
	return tok, nil
}

// rotate stores a refresh token the provider rotated and returns the ciphertext
// the access token should be cached under. oauth2 hands back the old refresh
// token when the provider sends none, so a non-rotating provider (Google)
// never gets here. A failure is logged, not returned: the access token is
// already in hand, and the old refresh token stays in the store.
func (s *Service) rotate(ctx context.Context, userID, bot string, oldEnc []byte, newRefresh string) []byte {
	newEnc, err := s.enc.encrypt([]byte(newRefresh))
	if err != nil {
		s.log.ErrorContext(ctx, "encrypt rotated refresh token", "err", err, "user_id", userID)
		return oldEnc
	}
	// The provider may have already invalidated the old token, so a rotation
	// it handed out must reach the store even if the caller's ctx ends right
	// now (a job cancelled mid-refresh); the write keeps its own bound.
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), requestTimeout)
	defer cancel()
	swap := TokenSwap{Old: oldEnc, New: newEnc}
	if err := s.store.ReplaceRefreshToken(wctx, userID, bot, s.provider.Name, swap); err != nil {
		s.log.ErrorContext(ctx, "store rotated refresh token", "err", err, "user_id", userID)
		return oldEnc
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
