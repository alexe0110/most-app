package oauth

import (
	"context"
	"time"
)

// State is a one-time OAuth state with its PKCE verifier, bound to a user, a
// bot of the series and a provider.
type State struct {
	Value     string
	UserID    string // internal user id (UUID)
	Bot       string
	Provider  string // Provider.Name of the Service that issued it
	Verifier  string // PKCE code verifier
	ExpiresAt time.Time
}

// Integration is a stored provider connection: the encrypted refresh token and
// its status.
type Integration struct {
	RefreshTokenEnc []byte
	Status          string
}

// TokenSwap is a refresh-token rotation: the ciphertext read from the store and
// the ciphertext of the token that replaces it.
type TokenSwap struct {
	Old, New []byte
}

// Store persists OAuth states and provider integrations. The interface is
// declared here, at the consumer; docsbot/postgres implements it. provider is
// passed explicitly so the adapter stays generic over the integrations table.
// An implementation may react to a saved or updated status in the same write
// (the bot's chosen cloud follows connect and disconnect).
type Store interface {
	SaveState(ctx context.Context, s State) error
	// TakeState fetches and deletes a state in one shot, returning
	// ErrStateNotFound if it is missing (unknown or already used).
	TakeState(ctx context.Context, state string) (State, error)

	SaveIntegration(ctx context.Context, userID, bot, provider, status string, refreshTokenEnc []byte) error
	// Integration returns the stored connection or ErrNoIntegration.
	Integration(ctx context.Context, userID, bot, provider string) (Integration, error)
	UpdateIntegrationStatus(ctx context.Context, userID, bot, provider, status string) error
	// ReplaceRefreshToken stores a rotated refresh token only if the row still
	// holds swap.Old; otherwise (a reconnect landed meanwhile) it does nothing
	// and returns nil.
	ReplaceRefreshToken(ctx context.Context, userID, bot, provider string, swap TokenSwap) error
}

// OnConnected is called after a successful connection to provider (its
// Provider.Name). The bot provides it to notify the user in Telegram; a
// returned error is logged, not fatal.
type OnConnected func(ctx context.Context, userID, provider string) error
