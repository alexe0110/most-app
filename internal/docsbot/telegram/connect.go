package telegram

import (
	"context"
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

// driveCounter counts documents not yet in the cloud.
type driveCounter interface {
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
	info screenInfo
}

// ConnectOption tunes NotifyConnected.
type ConnectOption func(*connectSettings)

// WithConnectSettings makes NotifyConnected also redraw the /settings message the
// user came from (remembered in msgs by the docs handlers) as the connected screen.
func WithConnectSettings(msgs *SettingsMessages, svc settingsReader) ConnectOption {
	return func(c *connectSettings) { c.msgs, c.svc = msgs, svc }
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

// NotifyConnected reports the committed outcome, checking the current grant
// again before each Telegram operation.
func NotifyConnected(b *tg.Bot, users userLookup, counter driveCounter, log *slog.Logger, opts ...ConnectOption) oauth.OnConnected {
	var cs connectSettings
	for _, opt := range opts {
		opt(&cs)
	}
	out := tg.NewSender(b.Client(), log)
	return func(ctx context.Context, notice oauth.Notice) error {
		chatID, err := users.TgUserID(ctx, notice.UserID)
		if err != nil {
			return fmt.Errorf("resolve tg user: %w", err)
		}
		if current, err := notice.Current(ctx); err != nil || !current {
			return err
		}
		cloud := cloudOf(docsbot.Provider(notice.Provider))
		if notice.OtherAccount {
			text := fmt.Sprintf(textStorageOtherAccount, cloud.Nom, cloud.Nom)
			_, err := out.TrySend(ctx, chatID, text, tg.WithKeyboard(disconnectAskKeyboard(docsbot.Provider(notice.Provider))))
			return out.IgnoreBlocked(ctx, err)
		}
		if notice.Busy {
			chosen := cloudOf(docsbot.Provider(notice.GuardProvider))
			text := fmt.Sprintf(textStorageBusy, cloud.Nom, chosen.Loc, chosen.Nom)
			_, err := out.TrySend(ctx, chatID, text)
			return out.IgnoreBlocked(ctx, err)
		}
		if notice.AccountUnknown {
			_, err := out.TrySend(ctx, chatID, fmt.Sprintf(textStorageAccountUnknown, cloud.Nom), tg.WithKeyboard(disconnectAskKeyboard(docsbot.Provider(notice.Provider))))
			cs.refresh(ctx, out, chatID, notice)
			return out.IgnoreBlocked(ctx, err)
		}
		text := fmt.Sprintf(textDriveConnected, cloud.Title)
		if notice.AccountChanged {
			text += "\n\n" + textAccountChanged
		}
		if _, err := out.TrySend(ctx, chatID, text); err != nil {
			return out.IgnoreBlocked(ctx, err)
		}
		log.InfoContext(ctx, "storage connected", "user_id", notice.UserID, "provider", notice.Provider)
		cs.refresh(ctx, out, chatID, notice)
		n, err := counter.NotBackedUpCount(ctx, docsbot.UserID(notice.UserID))
		if err != nil {
			return fmt.Errorf("count not backed up: %w", err)
		}
		if n == 0 {
			return nil
		}
		if current, err := notice.Current(ctx); err != nil || !current {
			return err
		}
		_, err = out.TrySend(ctx, chatID, fmt.Sprintf(textTransferOffer, cloud.Acc, n, plural(n, pluralDocumentOne, pluralDocumentFew, pluralDocumentMany)), tg.WithKeyboard(transferOfferKeyboard()))
		return out.IgnoreBlocked(ctx, err)
	}
}

// refresh edits a remembered /settings message only while its grant is current.
func (c connectSettings) refresh(ctx context.Context, out tg.Sender, chatID int64, notice oauth.Notice) {
	if c.msgs == nil || c.svc == nil {
		return
	}
	msgID, ok := c.msgs.m.Get(chatID)
	if !ok {
		return
	}
	view, err := c.svc.Settings(ctx, docsbot.UserID(notice.UserID))
	if err != nil {
		out.LogFailure(ctx, slog.LevelWarn, "load settings after connect", err, "user_id", notice.UserID)
		return
	}
	if current, err := notice.Current(ctx); err != nil || !current {
		out.LogFailure(ctx, slog.LevelWarn, "check settings after connect", err, "user_id", notice.UserID)
		return
	}
	// A connected screen needs no new consent URL. Creating one here would
	// let a stale callback initiate consent in a newer user lifecycle.
	text, kb := renderSettings(view, "", false, c.info)
	err = out.TryEdit(ctx, chatID, msgID, text, tg.WithHTML(), tg.WithKeyboard(kb))
	out.LogFailure(ctx, slog.LevelWarn, "edit settings after connect", err, "user_id", notice.UserID)
}
