package oauth

import (
	"context"
	"errors"
	"net/http"
	"time"

	"golang.org/x/oauth2"
)

// Callback handles GET on the provider's CallbackPath. The user is always
// redirected back to the bot; failures are logged with a reason, never with
// tokens, code or state. This is the one place this flow logs errors.
func (s *Service) Callback() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		q := r.URL.Query()

		if reason := q.Get("error"); reason != "" {
			// The user declined consent (or the provider refused). reason is a short
			// code such as "access_denied" — safe to log.
			s.log.InfoContext(ctx, "oauth consent not granted", "reason", reason)
			s.redirect(w, r)
			return
		}

		code := q.Get("code")
		state := q.Get("state")
		if code == "" || state == "" {
			s.log.WarnContext(ctx, "oauth callback missing code or state")
			s.redirect(w, r)
			return
		}

		st, err := s.store.TakeState(ctx, state)
		if err != nil {
			// Unknown, already used, or otherwise invalid state.
			s.log.WarnContext(ctx, "oauth callback rejected", "err", err)
			s.redirect(w, r)
			return
		}
		if err := s.checkState(st); err != nil {
			s.log.WarnContext(ctx, "oauth callback rejected", "err", err)
			s.redirect(w, r)
			return
		}

		if err := s.connect(ctx, st, code); err != nil {
			var ce *connectError
			if errors.As(err, &ce) {
				s.log.ErrorContext(ctx, ce.step, "err", ce.err, "user_id", st.UserID)
			} else {
				s.log.ErrorContext(ctx, "oauth connect failed", "err", err, "user_id", st.UserID)
			}
			s.redirect(w, r)
			return
		}

		if s.onConnected != nil {
			if err := s.onConnected(ctx, st.UserID, s.provider.Name); err != nil {
				// Non-fatal: the integration is stored; the user just missed the
				// Telegram ping.
				s.log.ErrorContext(ctx, "notify connected", "err", err, "user_id", st.UserID)
			}
		}

		s.redirect(w, r)
	}
}

// errNoRefreshToken means the exchange succeeded without a refresh token, so
// there is nothing to keep the connection alive with.
var errNoRefreshToken = errors.New("no refresh token")

// connectError names the failed step of connect; the step is the log message.
type connectError struct {
	step string
	err  error
}

func (e *connectError) Error() string { return e.step + ": " + e.err.Error() }
func (e *connectError) Unwrap() error { return e.err }

// connect exchanges the code for tokens and stores the encrypted refresh token
// as an active integration.
func (s *Service) connect(ctx context.Context, st State, code string) error {
	tok, err := s.config().Exchange(s.tokenCtx(ctx), code, oauth2.VerifierOption(st.Verifier))
	if err != nil {
		return &connectError{step: "oauth code exchange failed", err: err}
	}
	if tok.RefreshToken == "" {
		return &connectError{step: "oauth exchange returned no refresh token", err: errNoRefreshToken}
	}
	enc, err := s.enc.encrypt([]byte(tok.RefreshToken))
	if err != nil {
		return &connectError{step: "encrypt refresh token", err: err}
	}
	if err := s.store.SaveIntegration(ctx, st.UserID, st.Bot, s.provider.Name, StatusActive, enc); err != nil {
		return &connectError{step: "save integration", err: err}
	}
	return nil
}

// checkState rejects a taken state that is expired or was issued for another
// provider: its code belongs to that provider's consent and is never exchanged
// here.
func (s *Service) checkState(st State) error {
	if time.Now().After(st.ExpiresAt) {
		return ErrStateExpired
	}
	if st.Provider != s.provider.Name {
		return ErrStateWrongProvider
	}
	return nil
}

// redirect sends the user back to the bot. http.Redirect sets 302 Found.
func (s *Service) redirect(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, s.botURL, http.StatusFound)
}
