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
	note := manualEditNote(card.Doc)
	if note == "" && card.FileInOldFolder {
		note = fmt.Sprintf(textDriveFileStayed, cloudOf(docCloud(card.Doc, card.Chosen)).Loc)
	}
	d.showCard(ctx, b, p.at(), card, note)
}

// manualEditNote says that a change stays in Telegram when the bot does not
// follow it on the document's cloud copy; "" when it does or there is none.
func manualEditNote(doc docsbot.Document) string {
	if !doc.BackupReason.Manual() {
		return ""
	}
	note := textManualCopyEdit
	if doc.BackupReason == docsbot.BackupReasonIndependent {
		note = textSeparateCopyKept
	}
	return fmt.Sprintf(note, cloudOf(docCloud(doc, "")).Loc)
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

// onMore turns the card into the screen with everything else that can be done
// with the document. The message keeps where the card was opened from.
func (d *docs) onMore(ctx context.Context, b *bot.Bot, p press) {
	if p.data.docID == "" || !p.hasMsg {
		return
	}
	card, ok := d.loadCard(ctx, b, p, p.data.docID)
	if !ok {
		return
	}
	text, kb := renderMore(card)
	d.out(b).Edit(ctx, p.chatID, p.msgID, text, kb)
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
	d.out(b).Edit(ctx, chatID, msgID, cardTitle(card.Doc)+"\n\n"+textChangeCategory, categoryPickerKeyboard(id))
}

// onCardBack closes a screen shown in place of the card (the category picker,
// «Ещё», the reminder): the card comes back, keeping where it was opened from.
func (d *docs) onCardBack(ctx context.Context, b *bot.Bot, p press) {
	id := p.data.docID
	if id == "" || !p.hasMsg {
		return
	}
	d.restoreCard(ctx, b, p.user, p.at(), id)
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
	d.out(b).Edit(ctx, chatID, msgID, prompt, renameCancelKeyboard(id))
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
	d.restoreCard(ctx, b, user, p.at(), id)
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
	d.restoreCard(ctx, b, p.user, e.at(), e.id)
}

// restoreCard redraws a message as the document's card, keeping where it was
// opened from. A vanished document turns the message into the "gone" note.
func (d *docs) restoreCard(ctx context.Context, b *bot.Bot, user docsbot.UserID, at originKey, id docsbot.DocumentID) {
	card, err := d.svc.Card(ctx, user, id)
	if errors.Is(err, docsbot.ErrNotFound) {
		d.gone(ctx, b, at.chat, at.msg)
		return
	}
	if err != nil {
		d.log.ErrorContext(ctx, "restore card", "err", err, "user_id", user)
		return
	}
	d.showCard(ctx, b, at, card, "")
}

// showCard puts a document's card on a message, with note (HTML) under it unless
// empty, and keeps where the card was opened from for longer. On the document's
// own live status message the card stays that status, with its retry. A card that
// says the copy is being updated is noted for the worker, which redraws it then.
func (d *docs) showCard(ctx context.Context, b *bot.Bot, at originKey, card docsbot.Card, note string) {
	syncing := noteCard(d.updating, at, card.Doc)
	d.drawCard(ctx, b, at, card, note)
	if syncing {
		d.settleCard(ctx, b, card.Doc.UserID, card.Doc.ID, at)
	}
}

// settleCard redraws a card just drawn as being updated if that is over. The
// worker stores the outcome before it looks for the card: one that came before
// the drawing is stored by now, and a later one finds the card noted.
func (d *docs) settleCard(ctx context.Context, b *bot.Bot, user docsbot.UserID, id docsbot.DocumentID, at originKey) {
	card, err := d.svc.Card(ctx, user, id)
	if errors.Is(err, docsbot.ErrNotFound) {
		return // deleted from another message
	}
	if err != nil {
		d.log.WarnContext(ctx, "load card again", "err", err, "user_id", user, "doc_id", id)
		return
	}
	if card.Doc.Syncing() || !isNoted(d.updating, id, at) {
		return
	}
	d.drawCard(ctx, b, at, card, "")
	if !isNoted(d.updating, id, at) {
		dropRenamesOn(d.renames, at.chat, at.msg) // as in SyncDone: the card may have covered a prompt
	}
}

// drawCard is showCard without the wait for a sync; the caller notes the card.
func (d *docs) drawCard(ctx context.Context, b *bot.Bot, at originKey, card docsbot.Card, note string) {
	v := cardView{card: card, orig: d.origin(at.chat, at.msg)}
	if view, ok := d.statusAt(ctx, at, card.Doc); ok {
		v.card, v.status = view.Card(card.Doc), view.Message.ID
	}
	text := cardText(v.card)
	if note != "" {
		text += "\n\n" + note
	}
	d.out(b).editNoted(ctx, at, text, d.cardKeyboard(ctx, v))
	d.origins.Set(at, v.orig)
	if q, ok := d.searches.Get(at); ok {
		d.searches.Set(at, q) // «К списку» to a search needs its query for as long
	}
}

// statusAt is the status message of the document if it is the message at and
// about this document alone. A card on a batch status message was opened from
// the list that replaced the batch, and stays a card.
func (d *docs) statusAt(ctx context.Context, at originKey, doc docsbot.Document) (docsbot.StatusView, bool) {
	if doc.StatusMessageID == "" {
		return docsbot.StatusView{}, false
	}
	view, err := d.svc.StatusViewByID(ctx, doc.UserID, doc.StatusMessageID)
	if err != nil {
		// The plain card is still right, only without the retry.
		d.log.WarnContext(ctx, "load status view", "err", err, "user_id", doc.UserID, "doc_id", doc.ID)
		return docsbot.StatusView{}, false
	}
	m := view.Message
	return view, m.Kind == docsbot.StatusSingle && len(view.Lines) == 1 && m.ChatID == at.chat && m.MessageID == at.msg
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
		d.showCard(ctx, b, e.at(), card, manualEditNote(card.Doc))
	}
}

// renameHint re-arms the rename and tells, in the prompt message itself, what was wrong.
func (d *docs) renameHint(ctx context.Context, b *bot.Bot, tgUser int64, e renameEntry, hint string) {
	d.renames.Set(tgUser, e)
	d.out(b).Edit(ctx, e.chat, e.msg, hint, renameCancelKeyboard(e.id))
}

// sendFile resends a stored file from its card.
func (d *docs) sendFile(ctx context.Context, b *bot.Bot, chatID int64, doc docsbot.Document) {
	budget := maxRetryAfter
	if err := d.trySendFile(ctx, b, chatID, doc, &budget); err != nil {
		d.out(b).Send(ctx, chatID, textSendFailed, d.problemKeyboard("send_file"))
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

// sendCard sends a document's card as a new message, under header (HTML) unless
// empty.
func (d *docs) sendCard(ctx context.Context, b *bot.Bot, chatID int64, card docsbot.Card, header string) {
	text := cardText(card)
	if header != "" {
		text = header + "\n\n" + text
	}
	d.out(b).Send(ctx, chatID, text, d.cardKeyboard(ctx, cardView{card: card}))
}

// cardKeyboard is the card's keyboard with what the bot knows: the app folder on
// Yandex Disk and, when it can give back lost access to the copy, the consent link.
func (d *docs) cardKeyboard(ctx context.Context, v cardView) *models.InlineKeyboardMarkup {
	v.yandexFolder = d.yandexFolder
	if v.canReconnect() {
		v.reconnectURL, _ = d.connectURL(ctx, v.card.Doc.UserID) // "" when it failed, logged there
	}
	return v.keyboard()
}

// gone replaces a message about a vanished document with a way back to the catalog.
func (d *docs) gone(ctx context.Context, b *bot.Bot, chatID int64, msgID int) {
	d.out(b).Edit(ctx, chatID, msgID, textGone, myDocsKeyboard())
}

// onOpenCard renders a document's card in place of the list/search message, with
// «К списку» back to where it was opened from.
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
	d.origins.Set(p.at(), strings.Join(p.data.args, ":"))
	d.showCard(ctx, b, p.at(), card, "")
}
