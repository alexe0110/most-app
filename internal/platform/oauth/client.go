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
	ctx         context.Context // Token takes none; see the type comment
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

	refresh, err := s.enc.decrypt(ig.RefreshTokenEnc)
	if err != nil {
		return nil, fmt.Errorf("decrypt refresh token: %w", err)
	}
	tok, err := s.config().TokenSource(s.tokenCtx(ctx), &oauth2.Token{RefreshToken: string(refresh)}).Token()
	if err != nil {
		s.tokens.drop(key)
		if isInvalidGrant(err) {
			if uErr := s.store.UpdateIntegrationStatus(ctx, userID, bot, s.provider.Name, StatusRevoked); uErr != nil {
				s.log.ErrorContext(ctx, "mark integration revoked", "err", uErr, "user_id", userID)
			}
			return nil, ErrAccessRevoked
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

// Revoke revokes the user's grant at the provider and marks the integration revoked.
func (s *Service) Revoke(ctx context.Context, userID, bot string) error {
	return s.revokeWithStatus(ctx, userID, bot, StatusRevoked)
}

// revokeWithStatus revokes the user's grant at the provider and stores
// finalStatus. It holds the per-user lock, like a refresh: otherwise a rotation
// landing between reading the refresh token and storing the status would leave
// the new token alive at the provider, and a refresh finishing after the drop
// would cache a token past the revoke.
func (s *Service) revokeWithStatus(ctx context.Context, userID, bot, finalStatus string) error {
	key := tokenKey(userID, bot)
	unlock, err := s.tokens.lock(ctx, key)
	if err != nil {
		return fmt.Errorf("wait for token refresh: %w", err)
	}
	defer unlock()
	defer s.tokens.drop(key)

	ig, err := s.store.Integration(ctx, userID, bot, s.provider.Name)
	if err != nil {
		return err
	}
	refresh, err := s.enc.decrypt(ig.RefreshTokenEnc)
	if err != nil {
		return fmt.Errorf("decrypt refresh token: %w", err)
	}
	// Some providers revoke by access token; pass the cached one when there is.
	tok := &oauth2.Token{RefreshToken: string(refresh)}
	if cached, ok := s.tokens.get(key, ig.RefreshTokenEnc, time.Now()); ok {
		tok.AccessToken = cached.AccessToken
	}
	if err := s.provider.Revoke(ctx, s.httpClient, tok); err != nil {
		return err
	}
	if err := s.store.UpdateIntegrationStatus(ctx, userID, bot, s.provider.Name, finalStatus); err != nil {
		return fmt.Errorf("mark integration %s: %w", finalStatus, err)
	}
	return nil
}

// RevokeBestEffort revokes the user's grant at the provider and guarantees the
// integration ends up marked revoked locally, even when the provider is
// unreachable or the token is already gone. A provider-side failure is logged
// and swallowed; only a failure to mark the integration revoked in the store is
// returned. A missing integration is a no-op.
func (s *Service) RevokeBestEffort(ctx context.Context, userID, bot string) error {
	err := s.Revoke(ctx, userID, bot)
	if err == nil || errors.Is(err, ErrNoIntegration) {
		return nil
	}
	s.log.WarnContext(ctx, "oauth revoke failed; forcing local revoke", "err", err, "user_id", userID)
	return s.forceStatus(ctx, userID, bot, StatusRevoked)
}

// DisconnectBestEffort is RevokeBestEffort for a user-initiated disconnect: the
// integration ends up marked disconnected (not revoked), so later uploads fall
// back to Telegram silently instead of asking the user to reconnect.
func (s *Service) DisconnectBestEffort(ctx context.Context, userID, bot string) error {
	err := s.revokeWithStatus(ctx, userID, bot, StatusDisconnected)
	if err == nil || errors.Is(err, ErrNoIntegration) {
		return nil
	}
	s.log.WarnContext(ctx, "oauth disconnect failed; forcing local disconnect", "err", err, "user_id", userID)
	return s.forceStatus(ctx, userID, bot, StatusDisconnected)
}

// forceStatus stores status without the provider, under the per-user lock and
// dropping the cached token, for the same reasons as revokeWithStatus.
func (s *Service) forceStatus(ctx context.Context, userID, bot, status string) error {
	key := tokenKey(userID, bot)
	unlock, err := s.tokens.lock(ctx, key)
	if err != nil {
		return fmt.Errorf("mark integration %s: wait for token refresh: %w", status, err)
	}
	defer unlock()
	s.tokens.drop(key)
	if err := s.store.UpdateIntegrationStatus(ctx, userID, bot, s.provider.Name, status); err != nil {
		return fmt.Errorf("mark integration %s: %w", status, err)
	}
	return nil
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
