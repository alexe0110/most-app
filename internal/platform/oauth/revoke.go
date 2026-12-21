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
	return s.revokeWithStatus(ctx, userID, bot, StatusRevoked, false)
}

// revokeWithStatus holds the per-user lock through provider HTTP and the local
// write so a refresh or successful consent cannot interleave in this process.
func (s *Service) revokeWithStatus(ctx context.Context, userID, bot, finalStatus string, bestEffort bool) error {
	ctx, release, err := s.waitGrant(ctx, userID, bot)
	if err != nil {
		return fmt.Errorf("lock grant: %w", err)
	}
	defer release()
	key := tokenKey(userID, bot)
	unlock, err := s.tokens.lock(ctx, key)
	if err != nil {
		return fmt.Errorf("wait for token refresh: %w", err)
	}
	defer unlock()
	defer s.tokens.drop(key)

	var ig Integration
	if finalStatus == StatusDisconnected {
		ig, err = s.store.BeginDisconnect(ctx, userID, bot, s.provider.Name)
	} else {
		ig, err = s.store.Integration(ctx, userID, bot, s.provider.Name)
	}
	if err != nil {
		if bestEffort && errors.Is(err, ErrNoIntegration) {

			return nil
		}
		return err
	}
	// A disconnected grant keeps no token: there is nothing left to revoke.
	var tok *oauth2.Token
	enc := ig.RefreshTokenEnc
	if len(enc) > 0 {
		tok, enc, err = s.revokeToken(ctx, userID, bot, ig)
	}
	if err == nil && tok != nil {
		err = s.provider.Revoke(ctx, s.httpClient, tok)
	}
	if err != nil {
		if !bestEffort {
			return fmt.Errorf("revoke grant: %w", providerError{err})
		}
		s.log.WarnContext(ctx, "oauth provider revoke failed", "user_id", userID)
	}
	if finalStatus == StatusDisconnected {
		// The explicit disconnect cancels pending consent for this provider,
		// even when the user had no usable grant.
		ig.RefreshTokenEnc = enc
		return s.store.CompleteDisconnect(ctx, userID, bot, s.provider.Name, ig)
	}
	_, err = s.store.RevokeMatching(ctx, userID, bot, s.provider.Name, enc)
	if err != nil {
		return fmt.Errorf("mark integration revoked: %w", err)
	}
	return nil
}

// revokeToken returns the token to revoke and the matching stored ciphertext,
// including a rotation that occurred during refresh. A provider that revokes
// by access token gets a cached one or one refreshed under the same lock.
func (s *Service) revokeToken(ctx context.Context, userID, bot string, ig Integration) (*oauth2.Token, []byte, error) {
	refresh, err := s.enc.decrypt(ig.RefreshTokenEnc)
	if err != nil {
		return nil, ig.RefreshTokenEnc, fmt.Errorf("decrypt refresh token: %w", err)
	}
	tok := &oauth2.Token{RefreshToken: string(refresh)}
	if cached, ok := s.tokens.get(tokenKey(userID, bot), ig.RefreshTokenEnc, time.Now()); ok {
		tok.AccessToken = cached.AccessToken
	}
	if tok.AccessToken != "" || !s.provider.RevokeNeedsAccess {
		return tok, ig.RefreshTokenEnc, nil
	}
	fresh, enc, err := s.refreshLocked(ctx, userID, bot, ig, true)
	if isInvalidGrant(err) {
		return nil, enc, nil
	}
	return fresh, enc, err
}

// RevokeBestEffort marks the matching grant revoked locally even if the
// provider fails. A missing integration is a no-op.
func (s *Service) RevokeBestEffort(ctx context.Context, userID, bot string) error {
	return s.revokeWithStatus(ctx, userID, bot, StatusRevoked, true)
}

// DisconnectBestEffort marks the cloud disconnected and invalidates outstanding
// attempts for this provider, even if provider revocation fails.
func (s *Service) DisconnectBestEffort(ctx context.Context, userID, bot string) error {
	return s.revokeWithStatus(ctx, userID, bot, StatusDisconnected, true)
}
