package oauth

import (
	"context"
	"time"
)

// State is a one-time OAuth state with its PKCE verifier, bound to a user, a
// bot of the series and a provider. After claim, ClaimID is private and Value identifies cancellation.
type State struct {
	Value     string
	ClaimID   string
	UserID    string
	Bot       string
	Provider  string
	Verifier  string
	ExpiresAt time.Time
}

// Claim identifies the public state and its private replacement.
type Claim struct {
	State, Private, Bot, Provider string
}

// Integration is a stored provider connection. AccountKey is the opaque key of
// the account that granted it, "" while unknown; Generation grows with every
// consent.
type Integration struct {
	RefreshTokenEnc []byte
	Status          string
	AccountKey      string
	Generation      int64
}

// Grant is a new consent: the encrypted refresh token and the key of the
// account that gave it, "" when the provider did not tell.
type Grant struct {
	RefreshTokenEnc []byte
	AccountKey      string
}

// TokenSwap is a refresh-token rotation.
type TokenSwap struct {
	Old, New []byte
	Status   string
}

// ConnectionResult is the committed outcome. The guard identifies the grant
// that justified the outcome (the chosen grant in case of refusal). Busy is a
// refusal; OtherAccount says why: the same provider is active for another
// account. AccountChanged reports a connection for another account than the
// provider's previous, inactive one.
type ConnectionResult struct {
	GuardProvider  string
	Guard          Integration
	Busy           bool
	OtherAccount   bool
	AccountChanged bool
}

// Store persists OAuth states and integrations. Finalize consumes a valid
// claim and records the winning integration and bot-specific effects atomically.
type Store interface {
	SaveState(ctx context.Context, s State) error
	ClaimState(ctx context.Context, claim Claim) (State, error)
	DiscardClaim(ctx context.Context, st State) error
	CancelState(ctx context.Context, userID, bot, provider, cancellationID string) error
	Finalize(ctx context.Context, st State, grant Grant) (ConnectionResult, error)
	Integration(ctx context.Context, userID, bot, provider string) (Integration, error)
	// SetAccountKey records the account of a grant stored without one, only
	// while the grant is still expected: the same token, active, same generation.
	SetAccountKey(ctx context.Context, userID, bot, provider, accountKey string, expected Integration) error
	BeginDisconnect(ctx context.Context, userID, bot, provider string) (Integration, error)
	CompleteDisconnect(ctx context.Context, userID, bot, provider string, expected Integration) error
	RevokeMatching(ctx context.Context, userID, bot, provider string, enc []byte) (bool, error)
	ReplaceRefreshToken(ctx context.Context, userID, bot, provider string, swap TokenSwap) error
}

// Notice describes a committed connection outcome. Current rechecks its guard
// immediately before a bot side effect, since the database transaction cannot
// span Telegram HTTP calls.
type Notice struct {
	UserID, Provider, GuardProvider    string
	Busy, OtherAccount, AccountChanged bool
	// AccountUnknown indicates the provider could not confirm the new grant.
	AccountUnknown bool
	Current        func(context.Context) (bool, error)
}

// OnConnected reports a committed outcome to the bot.
type OnConnected func(ctx context.Context, notice Notice) error
