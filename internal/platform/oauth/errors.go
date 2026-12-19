package oauth

import "errors"

var (
	// ErrDisconnectSuperseded means the grant changed before disconnect finished.
	ErrDisconnectSuperseded = errors.New("oauth: disconnect superseded")
	// ErrStateNotFound means the callback state is unknown or already used.
	ErrStateNotFound = errors.New("oauth: state not found")
	// ErrNoIntegration means the user has not connected the provider.
	ErrNoIntegration = errors.New("oauth: no integration")
	// ErrAccessRevoked means the provider rejected the refresh token; the user
	// must reconnect. This is the domain-level meaning surfaced to callers.
	ErrAccessRevoked = errors.New("oauth: access revoked")
	// ErrAccessDisconnected means the user disconnected the integration
	// themselves; unlike ErrAccessRevoked there is nothing to reconnect.
	ErrAccessDisconnected = errors.New("oauth: access disconnected by user")
)
