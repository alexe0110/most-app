package oauth

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"time"

	"golang.org/x/oauth2"
)

// Keep work within the HTTP write budget, with requestTimeout reserved for
// deferred claim cleanup even if the callback context expires.
const callbackTimeout = 30 * time.Second

// Callback handles the provider redirect. Provider and database errors may
// contain authorization material, so log only the failed step.
func (s *Service) Callback() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		defer http.Redirect(w, r, s.botURL, http.StatusFound)
		ctx, cancel := context.WithTimeout(r.Context(), callbackTimeout)
		defer cancel()
		q := r.URL.Query()
		if q.Get("state") == "" {
			return
		}
		private, err := randomToken(stateBytes)
		if err != nil {
			s.log.ErrorContext(ctx, "generate oauth claim")
			return
		}
		st, err := s.store.ClaimState(ctx, Claim{State: q.Get("state"), Private: private, Bot: s.bot, Provider: s.provider.Name})
		if err != nil {
			s.log.InfoContext(ctx, "oauth callback rejected")
			return
		}
		defer s.discardClaim(ctx, st)
		if q.Get("error") != "" || q.Get("code") == "" {
			s.log.InfoContext(ctx, "oauth consent not granted")
			return
		}
		s.connect(ctx, st, q.Get("code"))
	}
}

func (s *Service) discardClaim(ctx context.Context, st State) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), requestTimeout)
	defer cancel()
	if err := s.store.DiscardClaim(ctx, st); err != nil {
		s.log.WarnContext(ctx, "discard oauth claim failed")
	}
}

func (s *Service) connect(ctx context.Context, st State, code string) {
	tok, err := s.config().Exchange(s.tokenCtx(ctx), code, oauth2.VerifierOption(st.Verifier))
	if err != nil || tok.RefreshToken == "" {
		s.log.InfoContext(ctx, "oauth exchange failed")
		return
	}
	// Ask before the final write: the transaction never spans provider HTTP.
	account, ok := s.grantAccount(ctx, tok)
	if !ok {
		return
	}
	enc, err := s.enc.encrypt([]byte(tok.RefreshToken))
	if err != nil {
		s.log.ErrorContext(ctx, "encrypt refresh token failed")
		return
	}
	// Serialize the final local write with token refresh and provider revoke.
	// Deletion can still invalidate the claim while exchange is in flight.
	grantCtx, release, err := s.waitGrant(ctx, st.UserID, st.Bot)
	if err != nil {
		s.log.WarnContext(ctx, "oauth finalization lock unavailable")
		return
	}
	key := tokenKey(st.UserID, st.Bot)
	unlock, err := s.tokens.lock(grantCtx, key)
	if err != nil {
		release()
		s.log.WarnContext(ctx, "oauth finalization cancelled")
		return
	}
	result, err := s.store.Finalize(grantCtx, st, Grant{RefreshTokenEnc: enc, AccountKey: account})
	if err == nil && !result.Busy {
		s.tokens.drop(key)
	}
	unlock()
	release()
	if err != nil {
		s.log.InfoContext(ctx, "oauth finalization rejected")
		return
	}
	if s.onConnected != nil {
		notice := s.notice(st, result)
		current, err := notice.Current(ctx)
		if err == nil && current {
			err = s.onConnected(ctx, notice)
		}
		if err != nil {
			s.log.ErrorContext(ctx, "notify connected failed")
		}
	}
}

func (s *Service) notice(st State, result ConnectionResult) Notice {
	current := func(ctx context.Context) (bool, error) {
		ig, err := s.store.Integration(ctx, st.UserID, st.Bot, result.GuardProvider)
		if errors.Is(err, ErrNoIntegration) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return ig.Generation == result.Guard.Generation && ig.Status == result.Guard.Status && bytes.Equal(ig.RefreshTokenEnc, result.Guard.RefreshTokenEnc), nil
	}
	return Notice{
		UserID: st.UserID, Provider: st.Provider, GuardProvider: result.GuardProvider,
		Busy: result.Busy, OtherAccount: result.OtherAccount, AccountChanged: result.AccountChanged,
		AccountUnknown: !result.Busy && result.Guard.AccountKey == "",
		Current:        current,
	}
}
