package telegram

import (
	"context"
	"fmt"
	"html"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/telegram/converter"
)

// Telegram keeps the name a file was first uploaded under, so the name of an album's PDF
// is asked for before the PDF is made. The converter has the album; the prompt is one of
// the docs adapter's (renames), on the message of the choice.

// pdfNameEntry is the prompt for the name of a PDF on the pressed message:
// d:<action>:<docID>:<token>. It reports false for data that names no album.
func (d *docs) pdfNameEntry(p press) (renameEntry, bool) {
	if d.albumPDFs == nil || !p.hasMsg || p.data.docID == "" || len(p.data.args) != 1 || p.data.args[0] == "" {
		return renameEntry{}, false
	}
	return renameEntry{id: p.data.docID, chat: p.chatID, msg: p.msgID, album: p.data.args[0]}, true
}

// albumRef is the album of a prompt for the name of its PDF, for the converter.
func (e renameEntry) albumRef(user docsbot.UserID, tgUser int64) converter.AlbumRef {
	return converter.AlbumRef{Token: e.album, User: user, TgUser: tgUser, ChatID: e.chat, MsgID: e.msg}
}

// onPDFName turns the choice about an album into the prompt for the name of its PDF. An
// album that can't become one is refused like by the "one PDF" button: in a message of
// its own, the choice stays.
func (d *docs) onPDFName(ctx context.Context, b *bot.Bot, p press) {
	e, ok := d.pdfNameEntry(p)
	if !ok {
		return
	}
	title, refusal := d.albumPDFs.ProposedTitle(e.albumRef(p.user, p.tgUser))
	if refusal != "" {
		d.out(b).Send(ctx, p.chatID, refusal)
		return
	}
	d.ask(ctx, b, p.tgUser, e, fmt.Sprintf(textPDFNamePrompt, html.EscapeString(title), docsbot.MaxTitleRunes))
}

// onPDFNameCancel ends the prompt and puts the choice about the album back. A press of a
// button the message has lost leaves the message alone: it shows something else.
func (d *docs) onPDFNameCancel(ctx context.Context, b *bot.Bot, p press) {
	e, ok := d.pdfNameEntry(p)
	if !ok {
		return
	}
	dropRename(d.renames, p.tgUser, p.chatID, p.msgID)
	if !p.onButton() {
		return
	}
	if _, _, known := d.albumPDFs.Choice(e.albumRef(p.user, p.tgUser)); !known {
		d.albumForgotten(ctx, b, e)
		return
	}
	d.restoreChoice(ctx, b, p.user, p.tgUser, e)
}

// restoreChoice turns the prompt for the name of a PDF back into the choice about its
// album. When the album does not wait for a name any more, the message is left alone: a
// build has it, or the album is forgotten and the «Отмена» of the prompt still works.
func (d *docs) restoreChoice(ctx context.Context, b *bot.Bot, user docsbot.UserID, tgUser int64, e renameEntry) {
	ref := e.albumRef(user, tgUser)
	if !d.albumPDFs.AwaitsName(ref) {
		return
	}
	if question, kb, ok := d.albumPDFs.Choice(ref); ok {
		d.out(b).Edit(ctx, e.chat, e.msg, question, kb)
	}
}

// albumForgotten answers «Отмена» under a prompt whose album is not remembered any more.
// What is left is to save its photos one by one: that needs the database only.
func (d *docs) albumForgotten(ctx context.Context, b *bot.Bot, e renameEntry) {
	kb := &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{{
		{Text: converter.BtnAlbumEach, CallbackData: docCB(actGroupPick, e.id)},
	}}}
	d.out(b).Edit(ctx, e.chat, e.msg, converter.TextAlbumOld, kb)
}

// applyPDFName takes the typed name: the user's message is removed, as with a rename,
// then the prompt message shows how the PDF is made, or what was wrong, and keeps
// waiting. It reports false, with nothing done, when the album does not wait for a name
// any more: the text is not one, and the message shows the work of the other button or
// has an «Отмена» that still works.
func (d *docs) applyPDFName(ctx context.Context, b *bot.Bot, user docsbot.UserID, e renameEntry, m *models.Message) bool {
	ref := e.albumRef(user, m.From.ID)
	if !d.albumPDFs.AwaitsName(ref) {
		return false
	}
	d.dropAnswer(ctx, b, m)
	title, err := docsbot.PDFTitle(m.Text)
	hint := titleHint(err)
	if hint == "" {
		d.albumPDFs.BuildNamed(ctx, b, ref, title)
		return true
	}
	// Asked once more, so that the album outlives the new wait as well. A refusal means
	// that the other button has just got it.
	if _, refusal := d.albumPDFs.ProposedTitle(ref); refusal == "" {
		d.ask(ctx, b, m.From.ID, e, hint)
	}
	return true
}
