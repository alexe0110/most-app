package telegram

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// onSticker takes a sticker the user sent: one of their own packs may be
// deleted or, in a sticker pack, become its cover; any other is offered for
// their pack. An animated or video one is refused before all that: the bot makes
// static packs only, and a cover in another format needs another upload.
func (h *handlers) onSticker(ctx context.Context, b *bot.Bot, upd *models.Update) {
	m := upd.Message
	s := m.Sticker
	out := h.out(b)
	if s.IsAnimated || s.IsVideo {
		out.Send(ctx, m.Chat.ID, textAnimated)
		return
	}
	u, ok := userOf(ctx, m.From)
	if !ok {
		return
	}
	d := draft{owner: u.TgID, fileID: s.FileID, uniqueID: s.FileUniqueID, emoji: s.Emoji, chat: m.Chat.ID}
	text := textForeign
	if s.SetName != "" {
		p, err := h.Svc.OwnPack(ctx, u, s.SetName)
		switch {
		case err == nil:
			d.setName, d.cover = p.Name, p.Kind == stickerbot.KindStickers
			text = fmt.Sprintf(textOwn, h.Svc.ShortTitle(p.Title))
		case !errors.Is(err, stickerbot.ErrNotFound):
			h.logFailure(ctx, "find own pack", err)
			out.Send(ctx, m.Chat.ID, textFailed)
			return
		}
	}
	tok := h.st.put(d)
	if _, err := out.TrySend(ctx, m.Chat.ID, text, tg.WithKeyboard(draftKeyboard(tok, d))); err != nil {
		out.LogFailure(ctx, slog.LevelWarn, "offer sticker", err)
		h.st.drafts.Delete(tok)
	}
}

// onCopy adds a foreign sticker to the user's pack, with its own emoji.
func (h *handlers) onCopy(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, tok string) {
	unlock, locked := h.st.lock(ctx, q.From.ID)
	if !locked {
		return
	}
	d, ok := h.st.take(tok, q.From.ID, func(d draft) bool { return !d.image && d.setName == "" })
	if !ok {
		h.staleButton(ctx, b, q, tok, false)
		unlock()
		return
	}
	unlock()
	h.out(b).Answer(ctx, q.ID)
	d.chat, d.msg = where(q)
	h.showResult(ctx, b, &d, textWorking, nil)
	emoji, err := stickerbot.ParseEmoji(d.emoji)
	if err != nil {
		emoji = []string{defaultEmoji}
	}
	h.addSticker(ctx, b, tok, d, emoji)
}

// onDeleteSticker removes the sticker from the user's pack: one the user sent, or
// the one the bot has just added, to undo that. The button is on a text prompt
// or under the sticker itself; a sticker message has no text to edit, so the
// result then comes as a new message.
func (h *handlers) onDeleteSticker(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, tok string) {
	out := h.out(b)
	unlock, locked := h.st.lock(ctx, q.From.ID)
	if !locked {
		return
	}
	d, ok := h.st.take(tok, q.From.ID, func(d draft) bool { return !d.image && d.setName != "" })
	if !ok {
		h.staleButton(ctx, b, q, tok, false)
		unlock()
		return
	}
	unlock()
	out.Answer(ctx, q.ID)
	d.chat, d.msg = where(q)
	if m := q.Message.Message; m != nil && m.Sticker != nil {
		out.ClearKeyboard(ctx, d.chat, d.msg)
		d.msg = 0
	}
	u, ok := userOf(ctx, &q.From)
	if !ok {
		return
	}
	remove := h.Svc.DeleteSticker
	if d.undo {
		remove = h.Svc.UndoAdd
	}
	p, err := remove(ctx, u, d.setName, d.uniqueID)
	if errors.Is(err, stickerbot.ErrStickerCopies) || errors.Is(err, stickerbot.ErrDeleteUnconfirmed) {
		// Which of the same stickers are left, the user sees only in the pack.
		h.logFailure(ctx, "delete sticker", err)
		pack := stickerbot.Pack{Kind: stickerbot.KindMosaic, Name: d.setName}
		if d.undo || d.cover {
			pack.Kind = stickerbot.KindStickers
		}
		h.show(ctx, b, d.chat, d.msg, explain(err).text, tg.WithKeyboard(openKeyboard(pack)))
		return
	}
	if err != nil {
		h.logFailure(ctx, "delete sticker", err)
		h.failDraft(ctx, b, tok, d, err)
		return
	}
	if p.Count == 0 {
		h.show(ctx, b, d.chat, d.msg, fmt.Sprintf(textDeletedLast, h.Svc.ShortTitle(p.Title)))
		return
	}
	h.show(ctx, b, d.chat, d.msg, fmt.Sprintf(textDeleted, h.Svc.ShortTitle(p.Title)), tg.WithKeyboard(openKeyboard(p)))
}
