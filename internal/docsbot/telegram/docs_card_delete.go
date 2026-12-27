package telegram

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/go-telegram/bot"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/emoji"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// onDeleteAsk asks to confirm before deleting.
func (d *docs) onDeleteAsk(ctx context.Context, b *bot.Bot, p press) {
	user := p.user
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
	active, err := d.svc.ActiveStorage(ctx, user)
	if err != nil {
		d.log.WarnContext(ctx, "active storage", "err", err, "user_id", user)
	}
	text, kb := renderDeleteConfirm(card, cloudState{active: active, known: err == nil}, d.yandexFolder)
	d.out(b).Edit(ctx, chatID, msgID, text, kb)
}

// onDeleteYes deletes the document. It answers the callback itself: a document
// that is gone already gets a toast only. That may be the second press of a
// double tap, and the message then has, or is about to get, the outcome of the
// first one, such as the note that the cloud file stayed.
func (d *docs) onDeleteYes(ctx context.Context, b *bot.Bot, p press) {
	toast := ""
	defer func() { d.out(b).Answer(ctx, p.queryID, tg.WithToast(toast)) }()
	user := p.user
	id := p.data.docID
	if id == "" {
		return
	}
	if !p.hasMsg {
		return
	}
	chatID, msgID := p.chatID, p.msgID
	deleted, err := d.svc.Delete(ctx, user, id)
	if errors.Is(err, docsbot.ErrNotFound) {
		toast = toastGone
		return
	}
	if err != nil {
		d.fail(ctx, b, chatID, "delete", err)
		return
	}
	toast = toastDone
	d.log.InfoContext(ctx, "document deleted", "user_id", user, "doc_id", id, "remote_kept", deleted.RemoteKept)
	// The message stops being a card; its origin is read once more below to return there.
	defer d.origins.Delete(originKey{chatID, msgID})
	if deleted.RemoteKept {
		// Cloud recovery may still be needed after local deletion.
		text := deletedRemoteText(deleted)
		keyboard := deletedRemoteKeyboard(deleted.Provider, d.yandexFolder, myDocsKeyboard())
		d.out(b).Edit(ctx, chatID, msgID, text, keyboard)
		return
	}
	d.returnToOrigin(ctx, b, p)
}

// returnToOrigin replaces the deleted card's message with the list, search or
// deadlines it was opened from, falling back to a plain "deleted" note.
func (d *docs) returnToOrigin(ctx context.Context, b *bot.Bot, p press) {
	user, chatID, msgID := p.user, p.chatID, p.msgID
	orig := d.origin(chatID, msgID)
	switch {
	case strings.HasPrefix(orig, "l:"):
		parts := strings.Split(orig, ":")
		cat, ok := docsbot.ParseCategory(parts[1])
		if !ok || len(parts) < 3 {
			d.editDeleted(ctx, b, chatID, msgID)
			return
		}
		page, _ := strconv.Atoi(parts[2])
		cp, err := d.svc.CategoryPage(ctx, user, cat, page)
		if err != nil {
			d.fail(ctx, b, chatID, "category page", err)
			return
		}
		if cp.Total > 0 {
			text, kb := renderCategoryPage(cp)
			d.out(b).Edit(ctx, chatID, msgID, text, kb)
			return
		}
		d.editCatalog(ctx, b, user, chatID, msgID)
	case orig == "s" || strings.HasPrefix(orig, "s:"):
		page := 1
		if _, arg, ok := strings.Cut(orig, ":"); ok {
			page, _ = strconv.Atoi(arg) // garbled: Search shows the first page
		}
		d.editSearch(ctx, b, p, page)
	case orig == "u":
		d.onUpcoming(ctx, b, p)
	default:
		d.editDeleted(ctx, b, chatID, msgID)
	}
}

// editDeleted shows the "deleted" note with a way back to the catalog.
func (d *docs) editDeleted(ctx context.Context, b *bot.Bot, chatID int64, msgID int) {
	d.out(b).Edit(ctx, chatID, msgID, emoji.Trash.Tag()+" "+textDeleted, myDocsKeyboard())
}

// onDeleteNo puts the card back in place of the confirmation.
func (d *docs) onDeleteNo(ctx context.Context, b *bot.Bot, p press) {
	if p.data.docID == "" || !p.hasMsg {
		return
	}
	if card, ok := d.loadCard(ctx, b, p, p.data.docID); ok {
		d.showCard(ctx, b, p.at(), card, "")
	}
}
