package telegram

import (
	"context"
	"fmt"
	"html"
	"strings"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/emoji"
	"github.com/alexe0110/most-app/internal/platform/handoff"
)

// start greets a new user and shows the catalog to one with documents. A deep
// link goes first: the button over inline results sends ?start=inline, the one under
// a result of Most Tools ?start=tools_save, any other payload is a campaign, whose
// user is greeted.
func (d *docs) start(ctx context.Context, b *bot.Bot, u *models.Update) {
	chatID := u.Message.Chat.ID
	payload := startPayload(u.Message.Text)
	if user, ok := userID(ctx); ok {
		d.svc.Start(ctx, user, sourcePayload(payload))
		if payload == startInline && d.startInline(ctx, b, chatID, user) {
			return
		}
		if payload == "" && d.startReturning(ctx, b, chatID, user) {
			return
		}
	}
	if payload == handoff.ToolsSave {
		d.startToolsSave(ctx, b, u.Message)
		return
	}
	text, kb := renderStart()
	d.out(b).Send(ctx, chatID, text, kb)
}

// startToolsSave answers ?start=tools_save: how to save here a file made by Most
// Tools. A /convert dialogue left open, often the one that led there, would take that
// file for itself, so it ends.
func (d *docs) startToolsSave(ctx context.Context, b *bot.Bot, m *models.Message) {
	text := fmt.Sprintf(textStartToolsSave, emoji.Inbox.Tag())
	if d.albumPDFs.Leave(ctx, b, m.Chat.ID, m.From.ID) {
		text += "\n\n" + textStartLeftConvert
	}
	d.out(b).Send(ctx, m.Chat.ID, text)
}

// startInline answers ?start=inline: with inline mode off, the user lands on
// its switch; with it on, the user is told how to use it. False when there is
// nothing to tell, the bot's name being unknown.
func (d *docs) startInline(ctx context.Context, b *bot.Bot, chatID int64, user docsbot.UserID) bool {
	view, err := d.svc.Settings(ctx, user)
	switch {
	case err != nil:
		d.fail(ctx, b, chatID, "settings", err)
	case !view.InlineEnabled:
		d.sendSettings(ctx, b, chatID, settingsInline, view)
	case d.botUsername != "":
		d.out(b).Send(ctx, chatID, fmt.Sprintf(textStartInline, html.EscapeString(d.botUsername)))
	default:
		return false
	}
	return true
}

// startReturning shows the catalog of a user who has documents, false for one
// who has none. When the catalog can't be read, a greeting is better than an error.
func (d *docs) startReturning(ctx context.Context, b *bot.Bot, chatID int64, user docsbot.UserID) bool {
	cat, err := d.svc.Catalog(ctx, user)
	if err != nil {
		d.log.ErrorContext(ctx, "catalog", "err", err, "user_id", user)
		return false
	}
	if cat.Total() == 0 {
		return false
	}
	text, kb := renderCatalog(cat)
	d.out(b).Send(ctx, chatID, text, kb)
	return true
}

func (d *docs) help(ctx context.Context, b *bot.Bot, u *models.Update) {
	text, kb := renderHelp(d.screenInfo())
	d.out(b).Send(ctx, u.Message.Chat.ID, text, kb)
}

// onHelp puts the help, or one of its topics, in place of the message. A topic
// the bot does not have (any more) leads to the help itself.
func (d *docs) onHelp(ctx context.Context, b *bot.Bot, p press) {
	if !p.hasMsg {
		return
	}
	text, kb := renderHelp(d.screenInfo())
	topic := ""
	if len(p.data.args) > 0 {
		topic = p.data.args[0]
	}
	switch {
	case topic == helpExpiry:
		date := d.svc.ExampleExpiry()
		opts, err := d.svc.ReminderOptions(date)
		if err != nil {
			d.fail(ctx, b, p.chatID, "help expiry", err)
			return
		}
		text, kb = renderHelpExpiry(date, opts)
	case topic == helpCloud:
		text, kb = renderHelpCloud(d.screenInfo())
	case topic == helpPDF:
		text, kb = renderHelpPDF(d.toolsButton(docsbot.ToolsFromHelp)...)
	case topic == helpChats && d.botUsername != "":
		text, kb = renderHelpChats(d.screenInfo())
	}
	d.out(b).Edit(ctx, p.chatID, p.msgID, text, kb)
}

// startInline is the /start deep-link payload of the button over inline results.
const startInline = "inline"

// startPayload returns the argument of /start (?start=<payload>), "" if none.
func startPayload(text string) string {
	_, arg, _ := strings.Cut(text, " ")
	return strings.TrimSpace(arg)
}

// sourcePayload is the /start argument as an acquisition source: the payload
// the bot sends itself is navigation, not a campaign, so it carries no source.
func sourcePayload(payload string) string {
	if payload == startInline {
		return ""
	}
	return payload
}
