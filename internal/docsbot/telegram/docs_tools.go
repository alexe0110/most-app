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
// places only, the answer to /convert with the buttons of the old converter and the
// help on PDFs, and only while the username of that bot is configured.

// toolsButton is the button of the offer in the help. It is not a link: Telegram
// does not tell the bot about a tap on one.
func toolsButton() models.InlineKeyboardButton {
	return models.InlineKeyboardButton{Text: btnTools, CallbackData: docCB(actTools, "", string(docsbot.ToolsFromHelp))}
}

// trackOffer records that the links to Most Tools were shown.
func (d *docs) trackOffer(ctx context.Context, entry docsbot.EventEntry) {
	if user, ok := userID(ctx); ok {
		d.svc.Track(ctx, user, docsbot.EventToolsOffer, docsbot.EventProps{Entry: entry})
	}
}

// onTools shows the offer in place of the topic of the help. A button under an old
// /convert dialogue leads to the answer that /convert gives now.
func (d *docs) onTools(ctx context.Context, b *bot.Bot, p press) {
	out := d.out(b)
	entry, known := toolsEntry(p.data)
	if d.toolsBot == "" || !known || !p.hasMsg {
		out.Answer(ctx, p.queryID, tg.WithToast(toastButtonGone))
		return
	}
	out.Answer(ctx, p.queryID)
	if entry == docsbot.ToolsFromConvert {
		d.sendConvertMoved(ctx, b, p.chatID)
		return
	}
	text, kb := renderTools(d.toolsBot, entry)
	if err := out.TryEdit(ctx, p.chatID, p.msgID, text, kb); err != nil {
		out.LogFailure(ctx, slog.LevelError, "show the offer of the other bot", err)
		return
	}
	d.trackOffer(ctx, entry)
}

// onToolsClose removes an offer that was opened from the old /convert dialogue.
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

// renderTools explains Most Tools (HTML), with a link per task. In the help there is
// also the way back; the answer to /convert has nothing to go back to.
func renderTools(username string, entry docsbot.EventEntry) (string, *models.InlineKeyboardMarkup) {
	about := textToolsAbout
	rows := [][]models.InlineKeyboardButton{{
		{Text: btnToolsPhoto, URL: handoff.Link(username, handoff.FilesPhoto)},
		{Text: btnToolsPDF, URL: handoff.Link(username, handoff.FilesPDF)},
		{Text: btnToolsMeta, URL: handoff.Link(username, handoff.FilesMeta)},
	}}
	if entry == docsbot.ToolsFromHelp {
		rows = append(rows, []models.InlineKeyboardButton{{Text: btnBack, CallbackData: docCB(actHelp, "", helpPDF)}})
	} else {
		about = textConvertMoved
	}
	return fmt.Sprintf(about, emoji.File.Tag()) + "\n\n" + fmt.Sprintf(textToolsHow, btnCardSend), &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}
