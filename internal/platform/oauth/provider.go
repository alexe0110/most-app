package oauth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

const (
	googleRevokeURL = "https://oauth2.googleapis.com/revoke"

	// Yandex documents its OAuth on oauth.yandex.ru; x/oauth2/yandex points at
	// .com, which the docs never mention, so the endpoint is spelled out here.
	yandexAuthURL   = "https://oauth.yandex.ru/authorize"
	yandexTokenURL  = "https://oauth.yandex.ru/token"
	yandexRevokeURL = "https://oauth.yandex.ru/revoke_token"
	// yandexDeviceName is what the user sees next to the grant in Yandex ID. It
	// is only a label: device_id comes from yandexDeviceSalt, so renaming it
	// would not move existing grants. It matches the Drive root folder name
	// (gdrive.DefaultRootFolder).
	yandexDeviceName = "Most Docs"
	// yandexDeviceSalt only keeps the raw internal user id from being sent as
	// the device id. It is in source, so it is not secret: anyone holding a
	// user id can recompute the device id. Changing it changes the device id of
	// every existing user: their next consent would land on another device.
	yandexDeviceSalt = "most-docs:"
	// yandexDeviceIDLen is within Yandex's 6-50 ASCII characters for device_id.
	yandexDeviceIDLen = 32
	// maxRevokeErrorBody caps how much of an error answer is read to find its code.
	maxRevokeErrorBody = 4 << 10
)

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
	// UserAuthParams returns per-user consent URL parameters (Yandex's
	// device_id); nil adds none. A func field for the same reason as Revoke.
	UserAuthParams func(userID string) map[string]string
	Revoke         RevokeFunc
	// RevokeNeedsAccess makes a revoke mint an access token when none is
	// cached: the provider revokes the access token, not the refresh token.
	RevokeNeedsAccess bool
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

// Yandex is the Yandex Disk provider: the app folder scope only. force_confirm
// lets the user pick the account on every consent; device_id and device_name
// bind the grant to a device, without which Yandex refuses to revoke it.
func Yandex(clientID, clientSecret string) Provider {
	return Provider{
		Name:              "yandex",
		Endpoint:          oauth2.Endpoint{AuthURL: yandexAuthURL, TokenURL: yandexTokenURL},
		Scopes:            []string{"cloud_api:disk.app_folder"},
		CallbackPath:      "/oauth/yandex/callback",
		AuthParams:        map[string]string{"force_confirm": "yes", "device_name": yandexDeviceName},
		UserAuthParams:    yandexDevice,
		Revoke:            YandexRevoke(yandexRevokeURL, clientID, clientSecret),
		RevokeNeedsAccess: true,
	}
}

// yandexDevice derives a stable device_id from the user id, so every consent
// of one user lands on the same device and the user id itself never reaches
// Yandex.
func yandexDevice(userID string) map[string]string {
	sum := sha256.Sum256([]byte(yandexDeviceSalt + userID))
	return map[string]string{"device_id": hex.EncodeToString(sum[:])[:yandexDeviceIDLen]}
}

// YandexRevoke revokes the access token at revokeURL, Yandex's revoke_token
// endpoint (a parameter so tests can point it at a fake).
func YandexRevoke(revokeURL, clientID, clientSecret string) RevokeFunc {
	return func(ctx context.Context, hc *http.Client, tok *oauth2.Token) error {
		if tok.AccessToken == "" {
			return errors.New("revoke at yandex: no access token")
		}
		form := url.Values{"access_token": {tok.AccessToken}, "client_id": {clientID}, "client_secret": {clientSecret}}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, revokeURL, strings.NewReader(form.Encode()))
		if err != nil {
			return fmt.Errorf("build revoke request: %w", err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

		resp, err := hc.Do(req)
		if err != nil {
			return fmt.Errorf("revoke at yandex: %w", err)
		}
		defer func() { _ = resp.Body.Close() }()

		if resp.StatusCode == http.StatusOK {
			return nil
		}
		var body struct {
			Error string `json:"error"`
		}
		// An unreadable body leaves Error empty, which is a failure below.
		_ = json.NewDecoder(io.LimitReader(resp.Body, maxRevokeErrorBody)).Decode(&body)
		// invalid_token: the token is already dead, which is what a revoke wants.
		// Anything else (unsupported_token_type for a grant without a device,
		// a 5xx) leaves it alive.
		if resp.StatusCode == http.StatusBadRequest && body.Error == "invalid_token" {
			return nil
		}
		return fmt.Errorf("revoke at yandex: status %d %s", resp.StatusCode, body.Error)
	}
}
