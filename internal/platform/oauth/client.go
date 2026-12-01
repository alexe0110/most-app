package oauth

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"golang.org/x/oauth2"
)

// Client returns an *http.Client that authenticates as the user and refreshes
// the access token automatically. A revoked grant surfaces as ErrAccessRevoked.
func (s *Service) Client(ctx context.Context, userID, bot string) (*http.Client, error) {
	src, err := s.tokenSource(ctx, userID, bot)
	if err != nil {
		return nil, err
	}
	return oauth2.NewClient(ctx, src), nil
}

// tokenSource loads and decrypts the refresh token, then forces one refresh so
// a revoked grant is detected now rather than mid-request. On invalid_grant the
// integration is marked revoked and ErrAccessRevoked is returned.
func (s *Service) tokenSource(ctx context.Context, userID, bot string) (oauth2.TokenSource, error) {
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

	refresh, err := s.enc.decrypt(ig.RefreshTokenEnc)
	if err != nil {
		return nil, fmt.Errorf("decrypt refresh token: %w", err)
	}

	src := s.config().TokenSource(s.tokenCtx(ctx), &oauth2.Token{RefreshToken: string(refresh)})
	if _, err := src.Token(); err != nil {
		if isInvalidGrant(err) {
			if uErr := s.store.UpdateIntegrationStatus(ctx, userID, bot, s.provider.Name, StatusRevoked); uErr != nil {
				s.log.ErrorContext(ctx, "mark integration revoked", "err", uErr, "user_id", userID)
			}
			return nil, ErrAccessRevoked
		}
		return nil, fmt.Errorf("refresh access token: %w", err)
	}
	return src, nil
}

// Revoke revokes the user's grant at the provider and marks the integration revoked.
func (s *Service) Revoke(ctx context.Context, userID, bot string) error {
	return s.revokeWithStatus(ctx, userID, bot, StatusRevoked)
}

// revokeWithStatus revokes the user's grant at the provider and stores finalStatus.
func (s *Service) revokeWithStatus(ctx context.Context, userID, bot, finalStatus string) error {
	ig, err := s.store.Integration(ctx, userID, bot, s.provider.Name)
	if err != nil {
		return err
	}
	refresh, err := s.enc.decrypt(ig.RefreshTokenEnc)
	if err != nil {
		return fmt.Errorf("decrypt refresh token: %w", err)
	}
	if err := s.provider.Revoke(ctx, s.httpClient, &oauth2.Token{RefreshToken: string(refresh)}); err != nil {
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
	if mErr := s.store.UpdateIntegrationStatus(ctx, userID, bot, s.provider.Name, StatusRevoked); mErr != nil {
		return fmt.Errorf("mark integration revoked: %w", mErr)
	}
	return nil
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
	if mErr := s.store.UpdateIntegrationStatus(ctx, userID, bot, s.provider.Name, StatusDisconnected); mErr != nil {
		return fmt.Errorf("mark integration disconnected: %w", mErr)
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
