package postgres

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/oauth"
)

// OAuthStore persists OAuth states and integrations; it implements oauth.Store.
// An integration change of the docs bot also moves the user's chosen cloud
// (docs_settings), in the same transaction; other bots' integrations leave it alone.
type OAuthStore struct {
	pool *pgxpool.Pool
	q    *Queries
	jobs UploadCanceller
}

var _ oauth.Store = (*OAuthStore)(nil)

// NewOAuthStore wires OAuthStore around an existing pool.
func NewOAuthStore(pool *pgxpool.Pool, jobs UploadCanceller) *OAuthStore {
	return &OAuthStore{pool: pool, q: New(pool), jobs: jobs}
}

// This file implements the platform/oauth Store port over the oauth_states and
// integrations tables. The interface is declared by the consumer (platform/oauth).

// SaveState persists a one-time OAuth state.
func (r *OAuthStore) SaveState(ctx context.Context, s oauth.State) error {
	uid, err := parseUUID(s.UserID)
	if err != nil {
		return err
	}
	return inTx(ctx, r.pool, func(q *Queries, _ pgx.Tx) error {
		if err := lockActiveOAuthUser(ctx, q, uid); err != nil {
			return err
		}
		if err := q.CreateOAuthState(ctx, CreateOAuthStateParams{
			State: oauth.CancellationID(s.Value), UserID: uid, Bot: s.Bot, Provider: s.Provider,
			Verifier: s.Verifier, ExpiresAt: pgtype.Timestamptz{Time: s.ExpiresAt, Valid: true},
		}); err != nil {
			return fmt.Errorf("create oauth state: %w", err)
		}
		return nil
	})
}

func lockActiveOAuthUser(ctx context.Context, q *Queries, uid pgtype.UUID) error {
	active, err := q.LockUserActive(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !active) {
		return oauth.ErrStateNotFound
	}
	if err != nil {
		return fmt.Errorf("lock oauth user: %w", err)
	}
	return nil
}

// ClaimState atomically replaces the public state with a private claim.
func (r *OAuthStore) ClaimState(ctx context.Context, c oauth.Claim) (oauth.State, error) {
	row, err := r.q.ClaimOAuthState(ctx, ClaimOAuthStateParams{
		State: oauth.CancellationID(c.State), Claim: c.Private, Bot: c.Bot, Provider: c.Provider,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return oauth.State{}, oauth.ErrStateNotFound
	}
	if err != nil {
		return oauth.State{}, fmt.Errorf("claim oauth state: %w", err)
	}
	return oauth.State{
		Value: oauth.CancellationID(c.State), ClaimID: c.Private, UserID: row.UserID.String(), Bot: row.Bot,
		Provider: row.Provider, Verifier: row.Verifier, ExpiresAt: row.ExpiresAt.Time,
	}, nil
}

// DiscardClaim removes a claimed state after an unsuccessful exchange.
func (r *OAuthStore) DiscardClaim(ctx context.Context, st oauth.State) error {
	if err := r.q.DeleteOAuthClaim(ctx, DeleteOAuthClaimParams{State: st.Value, Claim: st.ClaimID}); err != nil {
		return fmt.Errorf("discard oauth claim: %w", err)
	}
	return nil
}

// CancelState cancels one exact attempt, pending or claimed, for an active user.
func (r *OAuthStore) CancelState(ctx context.Context, userID, bot, provider, id string) error {
	uid, err := parseUUID(userID)
	if err != nil {
		return err
	}
	return inTx(ctx, r.pool, func(q *Queries, _ pgx.Tx) error {
		if err := lockActiveOAuthUser(ctx, q, uid); errors.Is(err, oauth.ErrStateNotFound) {
			return nil
		} else if err != nil {
			return err
		}
		if err := q.CancelOAuthState(ctx, CancelOAuthStateParams{State: id, UserID: uid, Bot: bot, Provider: provider}); err != nil {
			return fmt.Errorf("cancel oauth attempt: %w", err)
		}
		return nil
	})
}

// Finalize consumes a still-valid claim and atomically applies the connection.
func (r *OAuthStore) Finalize(ctx context.Context, st oauth.State, grant oauth.Grant) (oauth.ConnectionResult, error) {
	uid, err := parseUUID(st.UserID)
	if err != nil {
		return oauth.ConnectionResult{}, err
	}
	var result oauth.ConnectionResult
	err = inTx(ctx, r.pool, func(q *Queries, tx pgx.Tx) error {
		// Deletion, issuance and disconnect take this same lock before writes.
		if err := lockActiveOAuthUser(ctx, q, uid); err != nil {
			return err
		}
		createdAt, err := q.ConsumeOAuthClaim(ctx, ConsumeOAuthClaimParams{
			State: st.Value, Claim: st.ClaimID, UserID: uid, Bot: st.Bot, Provider: st.Provider,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return oauth.ErrStateNotFound
		}
		if err != nil {
			return fmt.Errorf("consume oauth claim: %w", err)
		}
		var previous GetCloudBindingRow
		if st.Bot == docsbot.BotName {
			previous, err = q.GetCloudBinding(ctx, uid)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("read prior connection: %w", err)
			}
		}
		result, err = finalizeIntegration(ctx, q, uid, st, grant)
		if err != nil || result.Busy {
			return err
		}
		if previous.Provider != "" {
			if err := q.ResetPendingUploads(ctx, ResetPendingUploadsParams{UserID: uid, Provider: previous.Provider}); err != nil {
				return fmt.Errorf("reset prior uploads: %w", err)
			}
			if err := r.jobs.CancelUploadsTx(ctx, tx, docsbot.UserID(uid.String())); err != nil {
				return fmt.Errorf("cancel prior uploads: %w", err)
			}
		}
		if err := q.DeleteOlderProviderOAuthStates(ctx, DeleteOlderProviderOAuthStatesParams{
			UserID: uid, Bot: st.Bot, Provider: st.Provider, CreatedAt: createdAt,
		}); err != nil {
			return fmt.Errorf("delete older oauth states: %w", err)
		}
		return nil
	})
	return result, err
}

// finalizeIntegration stores the grant unless the docs bot's chosen cloud is
// another active provider, or this provider is active for another account:
// then the result is Busy and nothing is written.
func finalizeIntegration(ctx context.Context, q *Queries, uid pgtype.UUID, st oauth.State, grant oauth.Grant) (oauth.ConnectionResult, error) {
	if st.Bot == docsbot.BotName {
		busy, err := chosenElsewhere(ctx, q, uid, st)
		if err != nil || busy.Busy {
			return busy, err
		}
	}
	stored, err := q.LockIntegration(ctx, LockIntegrationParams{UserID: uid, Bot: st.Bot, Provider: st.Provider})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return oauth.ConnectionResult{}, fmt.Errorf("lock integration: %w", err)
	}
	prev := integrationOf(stored) // the zero Integration when there is none
	admission := oauth.Admit(prev, grant.AccountKey)
	if admission.OtherAccount {
		return oauth.ConnectionResult{Busy: true, OtherAccount: true, GuardProvider: st.Provider, Guard: prev}, nil
	}
	row, err := q.UpsertIntegration(ctx, UpsertIntegrationParams{
		UserID: uid, Bot: st.Bot, Provider: st.Provider, RefreshTokenEnc: grant.RefreshTokenEnc, Status: oauth.StatusActive,
		AccountKey: pgtype.Text{String: grant.AccountKey, Valid: grant.AccountKey != ""},
	})
	if err != nil {
		return oauth.ConnectionResult{}, fmt.Errorf("upsert integration: %w", err)
	}
	if st.Bot == docsbot.BotName {
		if err := connectDocsCloud(ctx, q, uid, st); err != nil {
			return oauth.ConnectionResult{}, err
		}
	}
	return oauth.ConnectionResult{GuardProvider: st.Provider, Guard: integrationOf(row), AccountChanged: admission.AccountChanged}, nil
}

// chosenElsewhere refuses a grant while the docs bot's chosen cloud is another,
// active provider: one cloud at a time.
func chosenElsewhere(ctx context.Context, q *Queries, uid pgtype.UUID, st oauth.State) (oauth.ConnectionResult, error) {
	chosen, err := q.GetStorageProvider(ctx, uid)
	if err != nil {
		return oauth.ConnectionResult{}, fmt.Errorf("get storage provider: %w", err)
	}
	if chosen == "" || chosen == st.Provider {
		return oauth.ConnectionResult{}, nil
	}
	ig, err := q.GetIntegration(ctx, GetIntegrationParams{UserID: uid, Bot: st.Bot, Provider: chosen})
	if errors.Is(err, pgx.ErrNoRows) {
		return oauth.ConnectionResult{}, nil
	}
	if err != nil {
		return oauth.ConnectionResult{}, fmt.Errorf("get chosen integration: %w", err)
	}
	if ig.Status != oauth.StatusActive {
		return oauth.ConnectionResult{}, nil
	}
	return oauth.ConnectionResult{Busy: true, GuardProvider: chosen, Guard: integrationOf(ig)}, nil
}

// connectDocsCloud makes the connected provider the docs bot's chosen cloud,
// in the connection's transaction. Cached folders stay: each belongs to the
// account that found it, and another account never reads them.
func connectDocsCloud(ctx context.Context, q *Queries, uid pgtype.UUID, st oauth.State) error {
	if err := q.SetStorageProvider(ctx, SetStorageProviderParams{
		UserID: uid, StorageProvider: pgtype.Text{String: st.Provider, Valid: true},
	}); err != nil {
		return fmt.Errorf("set storage provider: %w", err)
	}
	return storeEvent(ctx, q, docsbot.Event{User: docsbot.UserID(st.UserID), Name: docsbot.EventDriveConnected,
		Props: docsbot.EventProps{Provider: docsbot.Provider(st.Provider)}})
}

// integrationOf maps a stored row to the platform's view of it.
func integrationOf(ig Integration) oauth.Integration {
	return oauth.Integration{RefreshTokenEnc: ig.RefreshTokenEnc, Status: ig.Status, AccountKey: ig.AccountKey.String, Generation: ig.Generation}
}

// Integration returns the stored connection or oauth.ErrNoIntegration.
func (r *OAuthStore) Integration(ctx context.Context, userID, bot, provider string) (oauth.Integration, error) {
	uid, err := parseUUID(userID)
	if err != nil {
		return oauth.Integration{}, err
	}
	ig, err := r.q.GetIntegration(ctx, GetIntegrationParams{UserID: uid, Bot: bot, Provider: provider})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return oauth.Integration{}, oauth.ErrNoIntegration
		}
		return oauth.Integration{}, fmt.Errorf("get integration: %w", err)
	}
	return integrationOf(ig), nil
}

// SetAccountKey records the account of a grant stored without one, if the
// grant is still the expected one.
func (r *OAuthStore) SetAccountKey(ctx context.Context, userID, bot, provider, accountKey string, expected oauth.Integration) error {
	uid, err := parseUUID(userID)
	if err != nil {
		return err
	}
	return inTx(ctx, r.pool, func(q *Queries, _ pgx.Tx) error {
		if err := q.SetIntegrationAccountKey(ctx, SetIntegrationAccountKeyParams{
			AccountKey: accountKey, UserID: uid, Bot: bot, Provider: provider,
			Generation: expected.Generation, RefreshTokenEnc: expected.RefreshTokenEnc,
		}); err != nil {
			return fmt.Errorf("set integration account: %w", err)
		}
		return nil
	})
}

// BeginDisconnect captures the grant before provider HTTP. If no grant exists,
// provider-only cancellation is completed under the same lock and the method
// returns ErrNoIntegration after commit.
func (r *OAuthStore) BeginDisconnect(ctx context.Context, userID, bot, provider string) (oauth.Integration, error) {
	uid, err := parseUUID(userID)
	if err != nil {
		return oauth.Integration{}, err
	}
	target := LockIntegrationParams{UserID: uid, Bot: bot, Provider: provider}
	var grant oauth.Integration
	err = inTx(ctx, r.pool, func(q *Queries, tx pgx.Tx) error {
		if err := lockActiveOAuthUser(ctx, q, uid); err != nil {
			return disconnectUserError(err)
		}
		ig, err := q.LockIntegration(ctx, target)
		if errors.Is(err, pgx.ErrNoRows) {
			return r.disconnectEffects(ctx, q, tx, target)
		}
		if err != nil {
			return fmt.Errorf("lock integration: %w", err)
		}
		grant = integrationOf(ig)
		return nil
	})
	if err == nil && grant.Status == "" {
		err = oauth.ErrNoIntegration
	}
	return grant, err
}

// CompleteDisconnect only applies local effects if the grant used by provider
// HTTP still matches. Deletion and issuance take the same user lock.
func (r *OAuthStore) CompleteDisconnect(ctx context.Context, userID, bot, provider string, expected oauth.Integration) error {
	uid, err := parseUUID(userID)
	if err != nil {
		return err
	}
	target := LockIntegrationParams{UserID: uid, Bot: bot, Provider: provider}
	return inTx(ctx, r.pool, func(q *Queries, tx pgx.Tx) error {
		if err := lockActiveOAuthUser(ctx, q, uid); err != nil {
			return disconnectUserError(err)
		}
		ig, err := q.LockIntegration(ctx, target)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && (ig.Generation != expected.Generation || ig.Status != expected.Status || !bytes.Equal(ig.RefreshTokenEnc, expected.RefreshTokenEnc))) {
			return oauth.ErrDisconnectSuperseded
		}
		if err != nil {
			return fmt.Errorf("lock integration: %w", err)
		}
		return r.disconnectEffects(ctx, q, tx, target)
	})
}

func disconnectUserError(err error) error {
	if errors.Is(err, oauth.ErrStateNotFound) {
		return oauth.ErrDisconnectSuperseded
	}
	return err
}

func (r *OAuthStore) disconnectEffects(ctx context.Context, q *Queries, tx pgx.Tx, target LockIntegrationParams) error {
	uid, bot, provider := target.UserID, target.Bot, target.Provider
	if err := q.DeleteProviderOAuthStates(ctx, DeleteProviderOAuthStatesParams{UserID: uid, Bot: bot, Provider: provider}); err != nil {
		return fmt.Errorf("delete provider oauth states: %w", err)
	}
	if err := q.DisconnectIntegration(ctx, DisconnectIntegrationParams{UserID: uid, Bot: bot, Provider: provider}); err != nil {
		return fmt.Errorf("disconnect integration: %w", err)
	}
	if bot != docsbot.BotName {
		return nil
	}
	chosen, err := q.GetStorageProvider(ctx, uid)
	if err != nil {
		return fmt.Errorf("get storage provider: %w", err)
	}
	if chosen != provider {
		return nil
	}
	if err := q.ClearStorageProvider(ctx, ClearStorageProviderParams{UserID: uid, StorageProvider: pgtype.Text{String: provider, Valid: true}}); err != nil {
		return fmt.Errorf("clear storage provider: %w", err)
	}
	// Document writes precede queue writes, as in SaveChosen and grouped upload.
	if err := q.ResetPendingUploads(ctx, ResetPendingUploadsParams{UserID: uid, Provider: provider}); err != nil {
		return fmt.Errorf("reset pending uploads: %w", err)
	}
	if err := r.jobs.CancelUploadsTx(ctx, tx, docsbot.UserID(uid.String())); err != nil {
		return fmt.Errorf("cancel uploads: %w", err)
	}
	return storeEvent(ctx, q, docsbot.Event{User: docsbot.UserID(uid.String()), Name: docsbot.EventDriveDisconnected,
		Props: docsbot.EventProps{Provider: docsbot.Provider(provider)}})
}

// ReplaceRefreshToken stores a rotated refresh token if the row still holds
// swap.Old; a lost race with a reconnect leaves the row as is.
func (r *OAuthStore) ReplaceRefreshToken(ctx context.Context, userID, bot, provider string, swap oauth.TokenSwap) error {
	uid, err := parseUUID(userID)
	if err != nil {
		return err
	}
	return inTx(ctx, r.pool, func(q *Queries, _ pgx.Tx) error {
		return q.ReplaceRefreshToken(ctx, ReplaceRefreshTokenParams{
			NewEnc: swap.New, UserID: uid, Bot: bot, Provider: provider, OldEnc: swap.Old, Status: swap.Status,
		})
	})
}

// RevokeMatching marks only the grant used by the failed refresh as revoked.
func (r *OAuthStore) RevokeMatching(ctx context.Context, userID, bot, provider string, enc []byte) (bool, error) {
	uid, err := parseUUID(userID)
	if err != nil {
		return false, err
	}
	var n int64
	err = inTx(ctx, r.pool, func(q *Queries, _ pgx.Tx) error {
		var err error
		n, err = q.RevokeMatchingIntegration(ctx, RevokeMatchingIntegrationParams{
			UserID: uid, Bot: bot, Provider: provider, RefreshTokenEnc: enc,
		})
		return err
	})
	if err != nil {
		return false, fmt.Errorf("revoke matching integration: %w", err)
	}
	return n != 0, nil
}
