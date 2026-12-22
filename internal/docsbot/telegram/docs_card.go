package telegram

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"strings"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// onSetCategory changes an existing document's category.
func (d *docs) onSetCategory(ctx context.Context, b *bot.Bot, p press) {
	user := p.user
	id := p.data.docID
	cat, ok := p.data.category()
	if !ok {
		return
	}
	if !p.hasMsg {
		return
	}
	chatID, msgID := p.chatID, p.msgID
	card, err := d.svc.Recategorize(ctx, user, id, cat)
	if errors.Is(err, docsbot.ErrNotFound) {
		d.gone(ctx, b, chatID, msgID)
		return
	}
	if errors.Is(err, docsbot.ErrUnknownCategory) {
		// A stale or forged button (Inbox is no target): like an unknown slug,
		// the card stays as it is.
		return
	}
	if err != nil {
		d.fail(ctx, b, chatID, "recategorize", err)
		return
	}
	d.log.InfoContext(ctx, "document recategorized", "user_id", user, "doc_id", card.Doc.ID, "category", cat)
	orig := d.origin(chatID, msgID)
	if card.Doc.BackupReason.Manual() {
		d.editCardText(ctx, b, chatID, msgID, cardText(card)+"\n"+textIndependentEdit, d.cardKB(ctx, card, orig), orig)
		return
	}
	if card.FileInOldFolder {
		stayed := fmt.Sprintf(textDriveFileStayed, cloudOf(docCloud(card.Doc, card.Chosen)).Loc)
		d.editCardText(ctx, b, chatID, msgID, cardText(card)+"\n"+stayed, d.cardKB(ctx, card, orig), orig)
		return
	}
	d.editCard(ctx, b, chatID, msgID, card, orig)
}

// loadCard loads the card a handler needs. It reports false when the handler must
// stop: a vanished document has turned the message into the "gone" note, and any
// other failure was reported to the user.
func (d *docs) loadCard(ctx context.Context, b *bot.Bot, p press, id docsbot.DocumentID) (docsbot.Card, bool) {
	card, err := d.svc.Card(ctx, p.user, id)
	if errors.Is(err, docsbot.ErrNotFound) {
		d.gone(ctx, b, p.chatID, p.msgID)
		return docsbot.Card{}, false
	}
	if err != nil {
		d.fail(ctx, b, p.chatID, "load card", err)
		return docsbot.Card{}, false
	}
	return card, true
}

// onChangeCat turns the card into the category picker.
func (d *docs) onChangeCat(ctx context.Context, b *bot.Bot, p press) {
	id := p.data.docID
	if id == "" {
		return
	}
	if !p.hasMsg {
		return
	}
	chatID, msgID := p.chatID, p.msgID
	card, ok := d.loadCard(ctx, b, p, id)
	if !ok {
		return
	}
	d.out(b).Edit(ctx, chatID, msgID, fmt.Sprintf(textChangeCategory, card.Doc.Title), tg.WithKeyboard(categoryPickerKeyboard(id)))
}

// onCardBack closes the category picker: the card comes back, keeping where it was opened from.
func (d *docs) onCardBack(ctx context.Context, b *bot.Bot, p press) {
	id := p.data.docID
	if id == "" || !p.hasMsg {
		return
	}
	d.restoreCard(ctx, b, p.user, p.chatID, p.msgID, id)
}

// onSend resends the original file from Telegram by its file_id.
func (d *docs) onSend(ctx context.Context, b *bot.Bot, p press) {
	user := p.user
	id := p.data.docID
	if id == "" {
		return
	}
	if !p.hasMsg {
		return
	}
	chatID := p.chatID
	card, err := d.svc.Card(ctx, user, id)
	if errors.Is(err, docsbot.ErrNotFound) {
		d.out(b).Send(ctx, chatID, textGone)
		return
	}
	if err != nil {
		d.fail(ctx, b, chatID, "load card", err)
		return
	}
	d.sendFile(ctx, b, chatID, card.Doc)
}

// onRenamePrompt arms the rename and turns the card's own message into the
// prompt, with a cancel button. Typing the name is the next text message.
func (d *docs) onRenamePrompt(ctx context.Context, b *bot.Bot, p press) {
	id := p.data.docID
	if id == "" {
		return
	}
	if !p.hasMsg {
		return
	}
	chatID, msgID := p.chatID, p.msgID
	// The prompt replaces the card, so it repeats the current title.
	card, ok := d.loadCard(ctx, b, p, id)
	if !ok {
		return
	}
	d.renames.Set(p.tgUser, renameEntry{id: id, chat: chatID, msg: msgID})
	prompt := fmt.Sprintf(textRenamePrompt, html.EscapeString(card.Doc.Title), docsbot.MaxTitleRunes)
	d.out(b).Edit(ctx, chatID, msgID, prompt, tg.WithHTML(), tg.WithKeyboard(renameCancelKeyboard(id)))
}

// onRenameCancel drops the rename armed on this message, if any, and puts the
// card back. Repeating it, or pressing it on a stale prompt, only redraws the card.
func (d *docs) onRenameCancel(ctx context.Context, b *bot.Bot, p press) {
	user := p.user
	id := p.data.docID
	if id == "" {
		return
	}
	if !p.hasMsg {
		return
	}
	chatID, msgID := p.chatID, p.msgID
	dropRename(d.renames, p.tgUser, chatID, msgID)
	d.restoreCard(ctx, b, user, chatID, msgID, id)
}

// releaseRename ends the user's armed rename when they press a button on another
// message and returns that message to the card it was.
func (d *docs) releaseRename(ctx context.Context, b *bot.Bot, p press) {
	e, ok := d.renames.Take(p.tgUser)
	if !ok {
		return
	}
	if p.hasMsg && e.chat == p.chatID && e.msg == p.msgID {
		return
	}
	d.restoreCard(ctx, b, p.user, e.chat, e.msg, e.id)
}

// restoreCard redraws a message as the document's card, keeping where it was
// opened from. A vanished document turns the message into the "gone" note.
func (d *docs) restoreCard(ctx context.Context, b *bot.Bot, user docsbot.UserID, chatID int64, msgID int, id docsbot.DocumentID) {
	card, err := d.svc.Card(ctx, user, id)
	if errors.Is(err, docsbot.ErrNotFound) {
		d.gone(ctx, b, chatID, msgID)
		return
	}
	if err != nil {
		d.log.ErrorContext(ctx, "restore card", "err", err, "user_id", user)
		return
	}
	orig := d.origin(chatID, msgID)
	d.showCard(ctx, b, user, chatID, msgID, card, orig)
}

// showCard puts a document's card on a message. A message that is the live status
// message of the document gets the status rendering instead, so its retry row and
// storage line stay; anything else gets the plain card.
func (d *docs) showCard(ctx context.Context, b *bot.Bot, user docsbot.UserID, chatID int64, msgID int, card docsbot.Card, orig string) {
	if view, err := d.svc.StatusView(ctx, user, card.Doc.ID); err == nil && view.Grouped &&
		view.Message.ChatID == chatID && view.Message.MessageID == msgID {
		text, kb := renderStatusMessage(view, d.yandexFolder)
		d.out(b).Edit(ctx, chatID, msgID, text, tg.WithHTML(), tg.WithKeyboard(kb))
		return
	}
	d.editCard(ctx, b, chatID, msgID, card, orig)
}

// applyRename takes the typed name: the user's message is removed (the chat stays
// clean), then the prompt message becomes the renamed card, or shows a hint and
// keeps waiting when the name is unusable.
func (d *docs) applyRename(ctx context.Context, b *bot.Bot, user docsbot.UserID, e renameEntry, m *models.Message) {
	// Cosmetic: a failure (too old, no right) is no reason to fail the rename.
	out := d.out(b)
	out.LogFailure(ctx, slog.LevelWarn, "delete user message", out.TryDelete(ctx, m.Chat.ID, m.ID))
	card, err := d.svc.Rename(ctx, user, e.id, m.Text)
	switch {
	case errors.Is(err, docsbot.ErrEmptyTitle):
		d.renameHint(ctx, b, m.From.ID, e, textRenameEmpty)
	case errors.Is(err, docsbot.ErrTitleTooLong):
		d.renameHint(ctx, b, m.From.ID, e, fmt.Sprintf(textRenameTooLong, docsbot.MaxTitleRunes))
	case errors.Is(err, docsbot.ErrNotFound):
		d.gone(ctx, b, e.chat, e.msg)
	case err != nil:
		d.fail(ctx, b, e.chat, "rename", err)
	default:
		d.log.InfoContext(ctx, "document renamed", "user_id", user, "doc_id", e.id)
		orig := d.origin(e.chat, e.msg)
		if card.Doc.BackupReason.Manual() {
			d.editCardText(ctx, b, e.chat, e.msg, cardText(card)+"\n"+textIndependentEdit, d.cardKB(ctx, card, orig), orig)
			return
		}
		d.showCard(ctx, b, user, e.chat, e.msg, card, orig)
	}
}

// renameHint re-arms the rename and tells, in the prompt message itself, what was wrong.
func (d *docs) renameHint(ctx context.Context, b *bot.Bot, tgUser int64, e renameEntry, hint string) {
	d.renames.Set(tgUser, e)
	d.out(b).Edit(ctx, e.chat, e.msg, hint, tg.WithHTML(), tg.WithKeyboard(renameCancelKeyboard(e.id)))
}

// sendFile resends a stored file from its card.
func (d *docs) sendFile(ctx context.Context, b *bot.Bot, chatID int64, doc docsbot.Document) {
	budget := maxRetryAfter
	if err := d.trySendFile(ctx, b, chatID, doc, &budget); err != nil {
		d.out(b).Send(ctx, chatID, textSendFailed, tg.WithKeyboard(d.problemKeyboard("send_file")))
	}
}

func (d *docs) trySendFile(ctx context.Context, b *bot.Bot, chatID int64, doc docsbot.Document, budget *time.Duration) error {
	caption := doc.Title + " · " + doc.Category.Label()
	op := "sendDocument"
	start := time.Now()
	err := d.retryOnRateLimit(ctx, budget, func() error {
		var msg *models.Message
		var err error
		switch doc.Kind {
		case docsbot.KindPhoto:
			op = "sendPhoto"
			msg, err = b.SendPhoto(ctx, &bot.SendPhotoParams{ChatID: chatID, Photo: &models.InputFileString{Data: doc.TgFileID}, Caption: caption})
		default:
			msg, err = b.SendDocument(ctx, &bot.SendDocumentParams{ChatID: chatID, Document: &models.InputFileString{Data: doc.TgFileID}, Caption: caption})
		}
		if err != nil {
			return err
		}
		if msg == nil || msg.ID <= 0 {
			return errExportConfirmation
		}
		return nil
	})
	tg.TraceAPI(ctx, d.log, op, start)
	if err != nil {
		d.log.ErrorContext(ctx, "send file", "err", tg.PrivateAPIError(op, err), "user_id", doc.UserID, "doc_id", doc.ID)
		return err
	}
	d.log.InfoContext(ctx, "document sent", "user_id", doc.UserID, "doc_id", doc.ID)
	return nil
}

func (d *docs) sendCard(ctx context.Context, b *bot.Bot, chatID int64, card docsbot.Card, header string) {
	text := cardText(card)
	if header != "" {
		text = header + "\n\n" + text
	}
	d.out(b).Send(ctx, chatID, text, tg.WithHTML(), tg.WithKeyboard(d.cardKB(ctx, card, "")))
}

// editCard replaces a message with a document's card and remembers where the
// card was opened from (orig) so "Назад" and returns survive later edits.
func (d *docs) editCard(ctx context.Context, b *bot.Bot, chatID int64, msgID int, card docsbot.Card, orig string) {
	d.editCardText(ctx, b, chatID, msgID, cardText(card), d.cardKB(ctx, card, orig), orig)
}

// editCardText is editCard with a prepared HTML text (the card plus a note).
func (d *docs) editCardText(ctx context.Context, b *bot.Bot, chatID int64, msgID int, text string, kb *models.InlineKeyboardMarkup, orig string) {
	d.out(b).Edit(ctx, chatID, msgID, text, tg.WithHTML(), tg.WithKeyboard(kb))
	d.origins.Set(originKey{chatID, msgID}, orig)
}

// cardKB is the card keyboard; a card whose sync failed on revoked access gets a
// reconnect link in place of "Повторить".
func (d *docs) cardKB(ctx context.Context, card docsbot.Card, orig string) *models.InlineKeyboardMarkup {
	if !revoked(card.Doc) {
		return cardKeyboard(card, orig, d.yandexFolder)
	}
	url, _ := d.connectURL(ctx, card.Doc.UserID)
	return cardKeyboardWith(card, orig, url, d.yandexFolder)
}

// gone replaces a message about a vanished document with a way back to the catalog.
func (d *docs) gone(ctx context.Context, b *bot.Bot, chatID int64, msgID int) {
	d.out(b).Edit(ctx, chatID, msgID, textGone, tg.WithKeyboard(myDocsKeyboard()))
}

// onOpenCard renders a document's card in place of the list/search message, with
// a "Назад" button back to where it was opened from.
func (d *docs) onOpenCard(ctx context.Context, b *bot.Bot, p press) {
	user := p.user
	id := p.data.docID
	if id == "" {
		return
	}
	if !p.hasMsg {
		return
	}
	chatID, msgID := p.chatID, p.msgID
	card, err := d.svc.OpenCard(ctx, user, id)
	if errors.Is(err, docsbot.ErrNotFound) {
		d.gone(ctx, b, chatID, msgID)
		return
	}
	if err != nil && card.Doc.ID == "" {
		d.fail(ctx, b, chatID, "load card", err)
		return
	}
	if err != nil {
		// The remote check failed on our side; the card read so far is still right to show.
		d.log.ErrorContext(ctx, "open card", "err", err, "user_id", user)
	}
	d.editCard(ctx, b, chatID, msgID, card, strings.Join(p.data.args, ":"))
}
