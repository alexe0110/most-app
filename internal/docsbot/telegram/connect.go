package telegram

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/go-telegram/bot/models"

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
// refusing a second cloud), counts documents not yet in the cloud and, for a
// refusal, tells which cloud is in the way.
type driveCounter interface {
	OnStorageConnected(ctx context.Context, user docsbot.UserID, provider docsbot.Provider) error
	NotBackedUpCount(ctx context.Context, user docsbot.UserID) (int, error)
	ChosenStorage(ctx context.Context, user docsbot.UserID) (docsbot.Provider, error)
	ActiveStorage(ctx context.Context, user docsbot.UserID) (docsbot.Provider, error)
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
// cloud refused because another one is chosen (an old connect offer, a consent
// page left open) is explained, with a way out: see busyNotice.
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
			log.InfoContext(ctx, "storage connect refused: another cloud is chosen", "user_id", userID, "provider", provider)
			text, kb, ok := cs.busyNotice(ctx, out, counter, docsbot.UserID(userID), docsbot.Provider(provider))
			if !ok {
				return nil
			}
			_, err := out.TrySend(ctx, chatID, text, tg.WithKeyboard(kb))
			return out.IgnoreBlocked(ctx, err)
		}
		if err != nil {
			return fmt.Errorf("storage connected: %w", err)
		}
		log.InfoContext(ctx, "storage folder cache reset", "user_id", userID, "provider", provider, "reason", "reconnect")
		cloud := cloudOf(docsbot.Provider(provider))
		if _, err := out.TrySend(ctx, chatID, fmt.Sprintf(textDriveConnected, cloud.Title)); err != nil {
			return out.IgnoreBlocked(ctx, err)
		}
		log.InfoContext(ctx, "storage connected", "user_id", userID, "provider", provider)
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

// busyNotice is the message refusing provider because the user chose another
// cloud: while that one works, it says to disconnect it in /settings; when it
// lost its access, it offers to reconnect (when a consent link can be built) or
// disconnect it right here. False
// when there is nothing to say: the choice was cleared in between (the next
// connect will go through) or it cannot be read (logged).
func (c connectSettings) busyNotice(ctx context.Context, out tg.Sender, counter driveCounter, user docsbot.UserID, provider docsbot.Provider) (string, *models.InlineKeyboardMarkup, bool) {
	chosen, err := counter.ChosenStorage(ctx, user)
	if err != nil {
		out.LogFailure(ctx, slog.LevelWarn, "chosen storage after refused connect", err, "user_id", user)
		return "", nil, false
	}
	if chosen == "" {
		return "", nil, false
	}
	active, err := counter.ActiveStorage(ctx, user)
	if err != nil {
		out.LogFailure(ctx, slog.LevelWarn, "active storage after refused connect", err, "user_id", user)
		return "", nil, false
	}
	refused, cur := cloudOf(provider), cloudOf(chosen)
	if active != "" {
		return fmt.Sprintf(textStorageBusy, refused.Nom, cur.Loc, cur.Nom), nil, true
	}
	// Disconnect first, reconnect below it, as on /settings.
	rows := [][]models.InlineKeyboardButton{{{Text: fmt.Sprintf(btnDisconnect, cur.Nom), CallbackData: docCB(actDisconnectAsk, "")}}}
	format := textStorageBusyRevokedNoLink
	if c.auth != nil {
		// The consent page of the chosen cloud: the wiring builds it from the choice.
		if url, err := c.auth.AuthURL(ctx, string(user), docsbot.BotName); err != nil {
			out.LogFailure(ctx, slog.LevelWarn, "build auth url after refused connect", err, "user_id", user)
		} else {
			rows = append(rows, []models.InlineKeyboardButton{{Text: btnReconnect, URL: url}})
			format = textStorageBusyRevoked
		}
	}
	text := fmt.Sprintf(format, refused.Nom, cur.Nom, refused.Nom)
	return text, &models.InlineKeyboardMarkup{InlineKeyboard: rows}, true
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
