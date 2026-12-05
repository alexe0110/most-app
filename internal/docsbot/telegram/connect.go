package telegram

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/oauth"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// userLookup resolves an internal user id to the Telegram chat to notify.
// Declared here, at the consumer; docsbot/postgres implements it.
type userLookup interface {
	TgUserID(ctx context.Context, userID string) (int64, error)
}

// driveCounter is the part of docsbot.Service the connect callback needs: it
// records the connect (resetting the user's cached folders of that cloud, or
// refusing a second cloud) and counts documents not yet in the cloud.
type driveCounter interface {
	OnStorageConnected(ctx context.Context, user docsbot.UserID, provider docsbot.Provider) error
	NotBackedUpCount(ctx context.Context, user docsbot.UserID) (int, error)
}

// settingsReader is the part of docsbot.Service that redraws the /settings
// screen once cloud storage is connected.
type settingsReader interface {
	Settings(ctx context.Context, user docsbot.UserID) (docsbot.SettingsView, error)
}

// connectSettings is what NotifyConnected needs to turn the user's /settings
// message into the connected screen.
type connectSettings struct {
	msgs *SettingsMessages
	svc  settingsReader
	auth Authorizer
	info screenInfo
}

// ConnectOption tunes NotifyConnected.
type ConnectOption func(*connectSettings)

// WithConnectSettings makes NotifyConnected also redraw the /settings message the
// user came from (remembered in msgs by the docs handlers) as the connected screen.
func WithConnectSettings(msgs *SettingsMessages, svc settingsReader, auth Authorizer) ConnectOption {
	return func(c *connectSettings) { c.msgs, c.svc, c.auth = msgs, svc, auth }
}

// WithConnectBot sets what the redrawn settings screen names: the bot's
// @username, the privacy page URL and the clouds a user can connect
// (ConnectClouds, as WithYandex sets them for the docs handlers). An empty username or URL
// leaves its line out.
func WithConnectBot(username, privacyURL string, clouds []docsbot.Provider) ConnectOption {
	return func(c *connectSettings) {
		c.info = screenInfo{botUsername: username, privacyURL: privacyURL, clouds: clouds}
	}
}

// NotifyConnected builds the OnConnected callback: after cloud storage is linked it tells
// the user, refreshes their /settings message when it is known, and offers to
// transfer any documents still only in Telegram, naming the connected cloud. A
// cloud refused because another one is active is only logged: /settings offers
// to connect a cloud only while none is chosen, so a refusal is a race.
func NotifyConnected(b *tg.Bot, users userLookup, counter driveCounter, log *slog.Logger, opts ...ConnectOption) oauth.OnConnected {
	var cs connectSettings
	for _, opt := range opts {
		opt(&cs)
	}
	out := tg.NewSender(b.Client(), log)
	return func(ctx context.Context, userID, provider string) error {
		chatID, err := users.TgUserID(ctx, userID)
		if err != nil {
			return fmt.Errorf("resolve tg user: %w", err)
		}
		err = counter.OnStorageConnected(ctx, docsbot.UserID(userID), docsbot.Provider(provider))
		if errors.Is(err, docsbot.ErrStorageBusy) {
			log.InfoContext(ctx, "storage connect refused: another cloud is active", "user_id", userID, "provider", provider)
			return nil
		}
		if err != nil {
			return fmt.Errorf("storage connected: %w", err)
		}
		log.InfoContext(ctx, "storage folder cache reset", "user_id", userID, "provider", provider, "reason", "reconnect")
		cloud := cloudOf(docsbot.Provider(provider))
		if _, err := out.TrySend(ctx, chatID, fmt.Sprintf(textDriveConnected, cloud.Title)); err != nil {
			return out.IgnoreBlocked(ctx, err)
		}
		log.InfoContext(ctx, "storage connected", "user_id", userID)
		cs.refresh(ctx, out, chatID, docsbot.UserID(userID))
		n, err := counter.NotBackedUpCount(ctx, docsbot.UserID(userID))
		if err != nil {
			return fmt.Errorf("count not backed up: %w", err)
		}
		if n == 0 {
			return nil
		}
		_, err = out.TrySend(ctx, chatID, fmt.Sprintf(textTransferOffer, cloud.Acc, n, plural(n, pluralDocumentOne, pluralDocumentFew, pluralDocumentMany)), tg.WithKeyboard(transferOfferKeyboard()))
		return out.IgnoreBlocked(ctx, err)
	}
}

// refresh edits the remembered /settings message into the connected screen. An
// unknown message (restart, expired) is skipped silently; a failure is logged
// at Warn and never fails the OAuth callback.
func (c connectSettings) refresh(ctx context.Context, out tg.Sender, chatID int64, user docsbot.UserID) {
	if c.msgs == nil || c.svc == nil {
		return
	}
	msgID, ok := c.msgs.m.Get(chatID)
	if !ok {
		return
	}
	view, err := c.svc.Settings(ctx, user)
	if err != nil {
		out.LogFailure(ctx, slog.LevelWarn, "load settings after connect", err, "user_id", user)
		return
	}
	var (
		url     string
		haveURL bool
	)
	if c.auth != nil {
		if u, err := c.auth.AuthURL(ctx, string(user), docsbot.BotName); err != nil {
			out.LogFailure(ctx, slog.LevelWarn, "build auth url after connect", err, "user_id", user)
		} else {
			url, haveURL = u, true
		}
	}
	text, kb := renderSettings(view, url, haveURL, c.info)
	err = out.TryEdit(ctx, chatID, msgID, text, tg.WithHTML(), tg.WithKeyboard(kb))
	out.LogFailure(ctx, slog.LevelWarn, "edit settings after connect", err, "user_id", user)
}
