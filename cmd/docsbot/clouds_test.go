package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/config"
	"github.com/alexe0110/most-app/internal/platform/gdrive"
	"github.com/alexe0110/most-app/internal/platform/oauth"
	"github.com/alexe0110/most-app/internal/platform/yadisk"
)

// nopStore is an oauth.Store that keeps nothing: wiring tests only build
// consent URLs.
type nopStore struct{}

func (nopStore) SaveState(context.Context, oauth.State) error { return nil }
func (nopStore) TakeState(context.Context, string) (oauth.State, error) {
	return oauth.State{}, oauth.ErrStateNotFound
}
func (nopStore) SaveIntegration(context.Context, string, string, string, string, []byte) error {
	return nil
}
func (nopStore) Integration(context.Context, string, string, string) (oauth.Integration, error) {
	return oauth.Integration{}, oauth.ErrNoIntegration
}
func (nopStore) UpdateIntegrationStatus(context.Context, string, string, string, string) error {
	return nil
}
func (nopStore) ReplaceRefreshToken(context.Context, string, string, string, oauth.TokenSwap) error {
	return nil
}

// fixedProvider answers StorageProvider with a fixed choice.
type fixedProvider struct {
	p   docsbot.Provider
	err error
}

func (f fixedProvider) StorageProvider(context.Context, docsbot.UserID) (docsbot.Provider, error) {
	return f.p, f.err
}

func testConfig(yandex bool) config.Config {
	cfg := config.Config{
		PublicURL:      "https://most.example",
		GoogleClientID: "gid", GoogleClientSecret: "gsecret",
		TokenEncKey:     base64.StdEncoding.EncodeToString(make([]byte, 32)),
		DriveRootFolder: gdrive.DefaultRootFolder,
	}
	if yandex {
		cfg.YandexClientID, cfg.YandexClientSecret = "yid", "ysecret"
	}
	return cfg
}

func testDeps() cloudDeps {
	return cloudDeps{store: nopStore{}, log: slog.New(slog.DiscardHandler)}
}

func TestNewClouds(t *testing.T) {
	tests := []struct {
		name          string
		yandex        bool
		wantProviders []docsbot.Provider
	}{
		{"yandex off: google only", false, []docsbot.Provider{docsbot.ProviderGoogle}},
		{"yandex on: both", true, []docsbot.Provider{docsbot.ProviderGoogle, docsbot.ProviderYandex}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cl, err := newClouds(testConfig(tt.yandex), testDeps())
			require.NoError(t, err)

			var got []docsbot.Provider
			for p := range cl.storages {
				got = append(got, p)
			}
			require.ElementsMatch(t, tt.wantProviders, got)
			require.Equal(t, tt.yandex, cl.yandex != nil)

			mux := http.NewServeMux()
			cl.registerCallbacks(mux)
			require.True(t, routed(t, mux, "/oauth/google/callback"))
			require.Equal(t, tt.yandex, routed(t, mux, "/oauth/yandex/callback"))
		})
	}
}

func routed(t *testing.T, mux *http.ServeMux, path string) bool {
	t.Helper()
	_, pattern := mux.Handler(httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
	return pattern != ""
}

func TestNewClouds_oauthErrors(t *testing.T) {
	t.Run("a bad config fails the build", func(t *testing.T) {
		cfg := testConfig(true)
		cfg.TokenEncKey = "short"

		_, err := newClouds(cfg, testDeps())
		require.ErrorContains(t, err, "new google oauth service")
	})
	t.Run("a broken yandex provider is reported by name", func(t *testing.T) {
		p := oauth.Yandex("yid", "ysecret")
		p.CallbackPath = ""

		_, err := newOAuth(testConfig(true), p, "yid", "ysecret", testDeps())
		require.ErrorContains(t, err, "new yandex oauth service")
	})
}

func TestChosenAuth(t *testing.T) {
	tests := []struct {
		name     string
		yandex   bool
		chosen   fixedProvider
		wantHost string
		wantErr  bool
	}{
		{"no cloud chosen: google", true, fixedProvider{}, "accounts.google.com", false},
		{"google chosen", true, fixedProvider{p: docsbot.ProviderGoogle}, "accounts.google.com", false},
		{"yandex chosen: yandex", true, fixedProvider{p: docsbot.ProviderYandex}, "oauth.yandex.ru", false},
		{"yandex chosen but off: google", false, fixedProvider{p: docsbot.ProviderYandex}, "accounts.google.com", false},
		{"lookup fails", true, fixedProvider{err: errors.New("db down")}, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cl, err := newClouds(testConfig(tt.yandex), testDeps())
			require.NoError(t, err)

			raw, err := cl.auth(tt.chosen).AuthURL(t.Context(), "user-1", docsbot.BotName)

			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			u, err := url.Parse(raw)
			require.NoError(t, err)
			require.Equal(t, tt.wantHost, u.Host)
		})
	}
}

func TestStorageErr(t *testing.T) {
	plain := errors.New("503")
	tests := []struct {
		in   error
		want error
	}{
		{nil, nil},
		{gdrive.ErrAccessRevoked, docsbot.ErrStorageRevoked},
		{yadisk.ErrAccessRevoked, docsbot.ErrStorageRevoked},
		{oauth.ErrAccessRevoked, docsbot.ErrStorageRevoked},
		{gdrive.ErrAccessDisconnected, docsbot.ErrStorageDisconnected},
		{yadisk.ErrAccessDisconnected, docsbot.ErrStorageDisconnected},
		{oauth.ErrAccessDisconnected, docsbot.ErrStorageDisconnected},
		{gdrive.ErrStorageFull, docsbot.ErrStorageFull},
		{yadisk.ErrStorageFull, docsbot.ErrStorageFull},
		{gdrive.ErrFileNotFound, docsbot.ErrRemoteMissing},
		{fmt.Errorf("yadisk move: %w", yadisk.ErrFileNotFound), docsbot.ErrRemoteMissing},
		{plain, plain},
	}
	for _, tt := range tests {
		name := "nil"
		if tt.in != nil {
			name = strings.ReplaceAll(tt.in.Error(), " ", "_")
		}
		t.Run(name, func(t *testing.T) {
			require.ErrorIs(t, storageErr(tt.in), tt.want)
		})
	}
}
