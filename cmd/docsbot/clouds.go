package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/config"
	"github.com/alexe0110/most-app/internal/platform/gdrive"
	"github.com/alexe0110/most-app/internal/platform/oauth"
	"github.com/alexe0110/most-app/internal/platform/yadisk"
)

// clouds are the cloud storages this build serves, with the OAuth flows that
// connect them. Yandex Disk is there only when configured.
type clouds struct {
	storages docsbot.Storages
	google   *oauth.Service
	yandex   *oauth.Service // nil when Yandex is off
}

// yandexAppFolder is the name of the app's folder on Yandex Disk
// («Приложения/<name>»): Yandex names it after the application registered in
// Yandex ID, so it changes only with that registration.
// internal/docsbot/web/templates/privacy.html repeats the name
// («Приложения/Most Files») and must change with it: the public page is
// static text, so this copy is forced by layering.
const yandexAppFolder = "Most Files"

// cloudDeps are what every cloud is built from.
type cloudDeps struct {
	store       oauth.Store
	folders     gdrive.FolderCache
	onConnected oauth.OnConnected // shared: the provider name tells the clouds apart
	log         *slog.Logger
	locker      oauth.GrantLocker
}

// newClouds builds Google Drive and, when cfg enables it, Yandex Disk.
func newClouds(cfg config.Config, d cloudDeps) (clouds, error) {
	google, err := newOAuth(cfg, oauth.Google(), cfg.GoogleClientID, cfg.GoogleClientSecret, d)
	if err != nil {
		return clouds{}, err
	}
	gd := gdrive.New(gdriveClients{oauth: google}, d.folders, gdrive.WithLogger(d.log), gdrive.WithRootFolder(cfg.DriveRootFolder), gdrive.WithFolderLocker(d.locker))
	c := clouds{
		storages: docsbot.Storages{docsbot.ProviderGoogle: gdriveStorage{oauthConn: oauthConn{oauth: google}, gd: gd}},
		google:   google,
	}
	if !cfg.YandexEnabled() {
		return c, nil
	}
	ya, err := newOAuth(cfg, oauth.Yandex(cfg.YandexClientID, cfg.YandexClientSecret), cfg.YandexClientID, cfg.YandexClientSecret, d)
	if err != nil {
		return clouds{}, err
	}
	yd := yadisk.New(yadiskTokens{oauth: ya}, yadisk.WithLogger(d.log))
	c.storages[docsbot.ProviderYandex] = yadiskStorage{oauthConn: oauthConn{oauth: ya}, yd: yd}
	c.yandex = ya
	return c, nil
}

// newOAuth builds the OAuth flow of one provider.
func newOAuth(cfg config.Config, p oauth.Provider, clientID, clientSecret string, d cloudDeps) (*oauth.Service, error) {
	svc, err := oauth.New(oauth.Config{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		TokenEncKey:  cfg.TokenEncKey,
		PublicURL:    cfg.PublicURL,
		Bot:          docsbot.BotName,
		BotURL:       botURL(cfg.TelegramBotUsername),
	}, p, d.store, d.onConnected, d.log, oauth.WithGrantLocker(d.locker))
	if err != nil {
		return nil, fmt.Errorf("new %s oauth service: %w", p.Name, err)
	}
	return svc, nil
}

// registerCallbacks routes every configured provider's OAuth callback.
func (c clouds) registerCallbacks(mux *http.ServeMux) {
	for _, svc := range []*oauth.Service{c.google, c.yandex} {
		if svc != nil {
			mux.HandleFunc("GET "+svc.CallbackPath(), svc.Callback())
		}
	}
}

// providerReader is the part of the documents repository chosenAuth reads.
type providerReader interface {
	StorageProvider(ctx context.Context, user docsbot.UserID) (docsbot.Provider, error)
}

// chosenAuth implements telegram.Authorizer for the "reconnect" links of
// /settings and the notifier: they lead to the cloud the user chose, Google
// Drive when none, so a revoked Yandex grant is not answered with Google's
// consent. Another cloud is connected through its own button, offered while
// no cloud is chosen.
type chosenAuth struct {
	repo   providerReader
	google *oauth.Service
	yandex *oauth.Service // nil when Yandex is off
}

func (c clouds) auth(repo providerReader) chosenAuth {
	return chosenAuth{repo: repo, google: c.google, yandex: c.yandex}
}

func (a chosenAuth) AuthURL(ctx context.Context, userID, bot string) (string, error) {
	// With Yandex off the choice cannot matter: skip the lookup so the
	// flag-off path behaves exactly as before Yandex existed.
	if a.yandex == nil {
		return a.google.AuthURL(ctx, userID, bot)
	}
	p, err := a.repo.StorageProvider(ctx, docsbot.UserID(userID))
	if err != nil {
		return "", fmt.Errorf("storage provider: %w", err)
	}
	if p == docsbot.ProviderYandex {
		return a.yandex.AuthURL(ctx, userID, bot)
	}
	return a.google.AuthURL(ctx, userID, bot)
}

// Cancel routes cancellation through the shared store, even when Yandex is disabled.
func (a chosenAuth) Cancel(ctx context.Context, userID, bot, provider, id string) error {
	return a.google.Cancel(ctx, userID, bot, provider, id)
}
