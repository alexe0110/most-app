package oauth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"golang.org/x/oauth2"
)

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
	tok, err := s.revokeToken(ctx, userID, bot, ig)
	if err != nil {
		return err
	}
	if tok != nil {
		if err := s.provider.Revoke(ctx, s.httpClient, tok); err != nil {
			return err
		}
	}
	if err := s.store.UpdateIntegrationStatus(ctx, userID, bot, s.provider.Name, finalStatus); err != nil {
		return fmt.Errorf("mark integration %s: %w", finalStatus, err)
	}
	return nil
}

// revokeToken returns the token to revoke at the provider, or nil when the
// grant is already dead and there is nothing to revoke. The caller holds the
// per-user lock. A provider that revokes by access token gets the cached one,
// or one refreshed now (under the same lock, not taking it again).
func (s *Service) revokeToken(ctx context.Context, userID, bot string, ig Integration) (*oauth2.Token, error) {
	refresh, err := s.enc.decrypt(ig.RefreshTokenEnc)
	if err != nil {
		return nil, fmt.Errorf("decrypt refresh token: %w", err)
	}
	tok := &oauth2.Token{RefreshToken: string(refresh)}
	if cached, ok := s.tokens.get(tokenKey(userID, bot), ig.RefreshTokenEnc, time.Now()); ok {
		tok.AccessToken = cached.AccessToken
	}
	if tok.AccessToken != "" || !s.provider.RevokeNeedsAccess {
		return tok, nil
	}
	fresh, err := s.refreshLocked(ctx, userID, bot, ig)
	if isInvalidGrant(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return fresh, nil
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
