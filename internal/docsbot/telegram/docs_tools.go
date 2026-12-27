package telegram

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/emoji"
	"github.com/alexe0110/most-app/internal/platform/handoff"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// The offer of Most Tools, the bot for one-off work with files. It is made in two
// places only, the start screen of /convert and the help on PDFs, and only while
// the username of that bot is configured.

// toolsButton is the button of the offer at entry, none when there is nothing to
// offer. It is not a link: Telegram does not tell the bot about a tap on one.
func (d *docs) toolsButton(entry docsbot.EventEntry) []models.InlineKeyboardButton {
	if d.toolsBot == "" {
		return nil
	}
	return []models.InlineKeyboardButton{{Text: btnTools, CallbackData: docCB(actTools, "", string(entry))}}
}

// onTools shows the offer. In the help it takes the place of the topic; under
// /convert it is a message of its own, so that the dialogue and its buttons go on.
func (d *docs) onTools(ctx context.Context, b *bot.Bot, p press) {
	out := d.out(b)
	entry, known := toolsEntry(p.data)
	if d.toolsBot == "" || !known || !p.hasMsg {
		out.Answer(ctx, p.queryID, tg.WithToast(toastToolsGone))
		return
	}
	out.Answer(ctx, p.queryID)
	text, kb := renderTools(d.toolsBot, entry)
	var err error
	if entry == docsbot.ToolsFromHelp {
		err = out.TryEdit(ctx, p.chatID, p.msgID, text, kb)
	} else {
		_, err = out.TrySend(ctx, p.chatID, text, kb)
	}
	if err != nil {
		out.LogFailure(ctx, slog.LevelError, "show the offer of the other bot", err)
		return
	}
	d.svc.Track(ctx, p.user, docsbot.EventToolsOffer, docsbot.EventProps{Entry: entry})
}

// onToolsClose removes the offer: the message of /convert is right above it.
func (d *docs) onToolsClose(ctx context.Context, b *bot.Bot, p press) {
	if !p.hasMsg {
		return
	}
	out := d.out(b)
	if err := out.TryDelete(ctx, p.chatID, p.msgID); err != nil { // Telegram deletes no message older than 48 hours
		out.LogFailure(ctx, slog.LevelWarn, "delete message", err)
		out.ClearKeyboard(ctx, p.chatID, p.msgID)
	}
}

// toolsEntry reads where the offer was opened, the first argument of the data.
func toolsEntry(c callbackData) (docsbot.EventEntry, bool) {
	if len(c.args) == 0 {
		return "", false
	}
	entry := docsbot.EventEntry(c.args[0])
	return entry, entry == docsbot.ToolsFromConvert || entry == docsbot.ToolsFromHelp
}

// renderTools explains Most Tools (HTML), with a link per task and the way back to
// where the offer was opened.
func renderTools(username string, entry docsbot.EventEntry) (string, *models.InlineKeyboardMarkup) {
	back := docCB(actToolsClose, "")
	if entry == docsbot.ToolsFromHelp {
		back = docCB(actHelp, "", helpPDF)
	}
	return fmt.Sprintf(textTools, emoji.File.Tag(), btnCardSend), &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{
		{
			{Text: btnToolsPhoto, URL: handoff.Link(username, handoff.FilesPhoto)},
			{Text: btnToolsPDF, URL: handoff.Link(username, handoff.FilesPDF)},
			{Text: btnToolsMeta, URL: handoff.Link(username, handoff.FilesMeta)},
		},
		{{Text: btnBack, CallbackData: back}},
	}}
}
