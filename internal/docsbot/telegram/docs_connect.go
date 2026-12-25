package telegram

import (
	"context"
	"fmt"
	"html"
	"net/url"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/oauth"
)

// ConnectClouds are the clouds a user can connect, in the order of their
// buttons: Google Drive, and Yandex Disk when it is configured. The one list for
// the docs handlers and the settings screen redrawn after a connection.
func ConnectClouds(yandexOn bool) []docsbot.Provider {
	if !yandexOn {
		return []docsbot.Provider{docsbot.ProviderGoogle}
	}
	return []docsbot.Provider{docsbot.ProviderGoogle, docsbot.ProviderYandex}
}

func (d *docs) connectClouds() []docsbot.Provider {
	return ConnectClouds(d.yandexAuth != nil)
}

// offerDrive nudges the user to connect cloud storage: a button per cloud opens
// the screen that explains what that cloud will ask.
func (d *docs) offerDrive(ctx context.Context, b *bot.Bot, chatID int64) {
	d.out(b).Send(ctx, chatID, textOfferDrive, connectAskKeyboard(d.connectClouds()))
}

// onConnectAsk sends the screen before the consent page of the pressed cloud
// with the link to it, or says which cloud is already linked. The button names
// its cloud; an old one without it means Google Drive, the only cloud there was.
func (d *docs) onConnectAsk(ctx context.Context, b *bot.Bot, p press) {
	provider := docsbot.ProviderGoogle
	if len(p.data.args) > 0 {
		provider = docsbot.Provider(p.data.args[0])
	}
	auth, intro, ok := d.connectScreen(provider)
	if !ok {
		return // a cloud this build does not offer (Yandex turned off since): nothing to explain
	}
	// A stale button of an old offer: a cloud is already linked, nothing to explain.
	view, err := d.svc.Settings(ctx, p.user)
	if err != nil {
		d.fail(ctx, b, p.chatID, "storage status", err)
		return
	}
	if view.Storage != "" {
		d.out(b).Send(ctx, p.chatID, cloudHead(view), &models.InlineKeyboardMarkup{
			InlineKeyboard: [][]models.InlineKeyboardButton{{settingsButton(btnCloud, settingsCloud)}},
		})
		return
	}
	link, ok := d.authURL(ctx, auth, p.user)
	if !ok {
		d.out(b).Send(ctx, p.chatID, textError, d.problemKeyboard("connect_link"))
		return
	}
	parsed, err := url.Parse(link)
	if err != nil {
		d.out(b).Send(ctx, p.chatID, textError, d.problemKeyboard("connect_link"))
		return
	}
	id := oauth.CancellationID(parsed.Query().Get("state"))
	d.out(b).Send(ctx, p.chatID, intro, connectIntroKeyboard(link, provider, id))
}

// connectScreen is the authorizer and the text of the screen before provider's
// consent page; false for a cloud the user cannot connect here.
func (d *docs) connectScreen(provider docsbot.Provider) (Authorizer, string, bool) {
	switch {
	case provider == docsbot.ProviderGoogle:
		return d.connectAuth, fmt.Sprintf(textConnectIntro, html.EscapeString(d.driveFolder)), true
	case provider == docsbot.ProviderYandex && d.yandexAuth != nil:
		return d.yandexAuth, fmt.Sprintf(textConnectIntroYandex, yandexAppsDir, html.EscapeString(d.yandexFolder)), true
	}
	return nil, "", false
}

// onConnectNo turns the screen before a cloud's consent page into a note that
// the connection can wait.
func (d *docs) onConnectNo(ctx context.Context, b *bot.Bot, p press) {
	if p.hasUser && len(p.data.args) == 2 {
		provider := docsbot.Provider(p.data.args[0])
		auth, _, ok := d.connectScreen(provider)
		if ok || provider == docsbot.ProviderYandex {
			if auth == nil {
				auth = d.auth
			}
			if err := auth.Cancel(ctx, string(p.user), docsbot.BotName, string(provider), p.data.args[1]); err != nil {
				d.fail(ctx, b, p.chatID, "cancel cloud consent", err)
				return
			}
		}
	}
	// Old buttons carry no identifier and only dismiss their own message.
	if !p.hasMsg {
		return
	}
	d.out(b).Edit(ctx, p.chatID, p.msgID, textConnectLater, nil)
}

// connectURL builds the reconnect consent URL (the user's chosen cloud, Google
// when none), false if unavailable.
func (d *docs) connectURL(ctx context.Context, user docsbot.UserID) (string, bool) {
	return d.authURL(ctx, nil, user)
}

// authURL builds a consent URL with a, or with the default authorizer when a is nil.
func (d *docs) authURL(ctx context.Context, a Authorizer, user docsbot.UserID) (string, bool) {
	if user == "" {
		return "", false
	}
	if a == nil {
		a = d.auth
	}
	url, err := a.AuthURL(ctx, string(user), docsbot.BotName)
	if err != nil {
		d.log.ErrorContext(ctx, "build auth url", "err", err)
		return "", false
	}
	return url, true
}
