package oauth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

const googleRevokeURL = "https://oauth2.googleapis.com/revoke"

// RevokeFunc revokes a grant at the provider. hc carries the Service timeout.
//
// A func field rather than a port (rule 9 exception): revocation differs per
// provider in shape, not in who implements it — Google revokes the refresh
// token, Yandex revokes the access token with a device id — and every provider
// is a plain value built in this package, so an interface would add a type per
// provider with nothing to swap.
type RevokeFunc func(ctx context.Context, hc *http.Client, tok *oauth2.Token) error

// Provider describes one OAuth provider. A Service serves exactly one.
type Provider struct {
	Name         string // stored as integrations.provider and oauth_states.provider
	Endpoint     oauth2.Endpoint
	Scopes       []string
	CallbackPath string            // route on the shared HTTP mux
	AuthParams   map[string]string // extra consent URL parameters
	Revoke       RevokeFunc
}

// validate rejects a Provider missing what every flow step needs.
func (p Provider) validate() error {
	switch {
	case p.Name == "":
		return errors.New("oauth provider: empty name")
	case p.CallbackPath == "":
		return fmt.Errorf("oauth provider %s: empty callback path", p.Name)
	case p.Endpoint.TokenURL == "":
		return fmt.Errorf("oauth provider %s: empty token url", p.Name)
	case p.Revoke == nil:
		return fmt.Errorf("oauth provider %s: no revoke", p.Name)
	}
	return nil
}

// Google is the Google Drive provider: drive.file scope; offline + consent
// make Google return a refresh token on every consent.
func Google() Provider {
	return Provider{
		Name:         "google",
		Endpoint:     google.Endpoint,
		Scopes:       []string{"https://www.googleapis.com/auth/drive.file"},
		CallbackPath: "/oauth/google/callback",
		AuthParams:   map[string]string{"access_type": "offline", "prompt": "consent"},
		Revoke:       GoogleRevoke(googleRevokeURL),
	}
}

// GoogleRevoke revokes the refresh token at revokeURL, Google's revocation
// endpoint (a parameter so tests can point it at a fake).
func GoogleRevoke(revokeURL string) RevokeFunc {
	return func(ctx context.Context, hc *http.Client, tok *oauth2.Token) error {
		form := url.Values{"token": {tok.RefreshToken}}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, revokeURL, strings.NewReader(form.Encode()))
		if err != nil {
			return fmt.Errorf("build revoke request: %w", err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

		resp, err := hc.Do(req)
		if err != nil {
			return fmt.Errorf("revoke at google: %w", err)
		}
		defer func() { _ = resp.Body.Close() }()

		// Google answers 200 on success and 400 when the token is already invalid;
		// both leave it unusable, so only a 5xx is a real failure.
		if resp.StatusCode >= http.StatusInternalServerError {
			return fmt.Errorf("revoke at google: status %d", resp.StatusCode)
		}
		return nil
	}
}
