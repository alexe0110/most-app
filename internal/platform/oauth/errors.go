package oauth

import "errors"

var (
	// ErrStateNotFound means the callback state is unknown or already used.
	ErrStateNotFound = errors.New("oauth: state not found")
	// ErrStateExpired means the state outlived its TTL.
	ErrStateExpired = errors.New("oauth: state expired")
	// ErrStateWrongProvider means the state was issued for another provider's
	// consent, so its code must not be exchanged here.
	ErrStateWrongProvider = errors.New("oauth: state of another provider")
	// ErrNoIntegration means the user has not connected the provider.
	ErrNoIntegration = errors.New("oauth: no integration")
	// ErrAccessRevoked means the provider rejected the refresh token; the user
	// must reconnect. This is the domain-level meaning surfaced to callers.
	ErrAccessRevoked = errors.New("oauth: access revoked")
	// ErrAccessDisconnected means the user disconnected the integration
	// themselves; unlike ErrAccessRevoked there is nothing to reconnect.
	ErrAccessDisconnected = errors.New("oauth: access disconnected by user")
)
