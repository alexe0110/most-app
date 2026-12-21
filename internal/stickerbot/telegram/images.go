package telegram

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"strings"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// imageMIMEHint lets us defer downloading a likely image until the user chose
// an action. The decoder verifies bytes even when the MIME label is familiar.
func imageMIMEHint(label string) bool {
	typ, _, err := mime.ParseMediaType(label)
	if err != nil {
		return false
	}
	switch typ {
	case "image/jpeg", "image/jpg", "image/pjpeg", "image/png", "image/x-png", "image/webp", "image/x-webp":
		return true
	}
	return false
}

// imageOf returns the message's image as a file id; problem text otherwise.
func imageOf(m *models.Message) (string, string) {
	if n := len(m.Photo); n > 0 {
		return m.Photo[n-1].FileID, "" // the largest size comes last
	}
	d := m.Document
	if d.FileSize > tg.MaxFileBytes {
		return "", textFileTooLarge
	}
	return d.FileID, ""
}

// onImage takes a picture. Emoji in the caption make the sticker at once;
// otherwise the bot asks for the emoji and offers the mosaic.
func (h *handlers) onImage(ctx context.Context, b *bot.Bot, u *models.Update) {
	m := u.Message
	out := h.out(b)
	fileID, bad := imageOf(m)
	if bad != "" {
		out.Send(ctx, m.Chat.ID, bad)
		return
	}
	d := draft{owner: m.From.ID, fileID: fileID, image: true, chat: m.Chat.ID}
	if emoji, err := stickerbot.ParseEmoji(m.Caption); err == nil {
		d.msg = out.Send(ctx, m.Chat.ID, textWorking)
		h.addSticker(ctx, b, "", d, emoji)
		return
	}
	if len(m.Photo) == 0 && !imageMIMEHint(m.Document.MimeType) {
		u, ok := userOf(ctx, m.From)
		if !ok {
			return
		}
		if err := h.Svc.CheckImage(ctx, u, fileID); err != nil {
			h.logFailure(ctx, "check image", err)
			text := explain(err).text
			if errors.Is(err, stickerbot.ErrUnsupportedImage) {
				text = textNotImage
			}
			out.Send(ctx, m.Chat.ID, text)
			return
		}
	}
	tok := h.st.put(d)
	msg, err := out.TrySend(ctx, m.Chat.ID, textAskEmoji, tg.WithKeyboard(emojiKeyboard(tok)))
	if err != nil {
		out.LogFailure(ctx, logLevel(err), "ask emoji", err)
		return
	}
	h.st.prompted(tok, d, m.Chat.ID, msg)
}

// onEmojiButton makes the sticker with the emoji the user picked.
func (h *handlers) onEmojiButton(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, rest string) {
	out := h.out(b)
	tok, emoji, ok := parseEmojiData(rest)
	if !ok {
		out.Answer(ctx, q.ID)
		return
	}
	d, ok := h.st.take(tok, q.From.ID)
	if !ok {
		h.staleButton(ctx, b, q)
		return
	}
	out.Answer(ctx, q.ID)
	d.chat, d.msg = where(q)
	d.msg = h.show(ctx, b, d.chat, d.msg, textWorking)
	h.addSticker(ctx, b, tok, d, []string{emoji})
}

// onText handles plain text: a pack title the bot asked for, or emoji for the
// newest picture.
func (h *handlers) onText(ctx context.Context, b *bot.Bot, u *models.Update) {
	m := u.Message
	out := h.out(b)
	if m.From == nil {
		return
	}
	if strings.HasPrefix(m.Text, "/") {
		h.feedback.Drop(m.From.ID) // any command leaves the support mode, an unknown one too
		out.Send(ctx, m.Chat.ID, textHelp)
		return
	}
	if _, ok := h.st.titles.Take(m.From.ID); ok {
		h.setTitle(ctx, b, m)
		return
	}
	emoji, parseErr := stickerbot.ParseEmoji(m.Text)
	p, has := h.st.last.Get(m.From.ID)
	switch {
	case !has:
		out.Send(ctx, m.Chat.ID, textNoDraft)
	case parseErr != nil:
		out.Send(ctx, m.Chat.ID, textNotEmoji)
	default:
		d, ok := h.st.take(p.tok, m.From.ID)
		if !ok {
			out.Send(ctx, m.Chat.ID, textNoDraft)
			return
		}
		out.ClearKeyboard(ctx, p.chat, p.msg) // the prompt above is answered
		d.chat, d.msg = m.Chat.ID, out.Send(ctx, m.Chat.ID, textWorking)
		h.addSticker(ctx, b, p.tok, d, emoji)
	}
}

// addSticker runs AddSticker for a draft whose status message (d.msg) already
// says the bot is working, and puts the result there. The new sticker follows
// as a message with a delete button, so a wrong one is undone in a tap. tok is
// the draft's token, to bring its buttons back after a failure worth retrying;
// empty when the draft had none.
func (h *handlers) addSticker(ctx context.Context, b *bot.Bot, tok string, d draft, emoji []string) {
	u, ok := userOf(ctx, &models.User{ID: d.owner})
	if !ok {
		return
	}
	res, err := h.Svc.AddSticker(ctx, u, d.fileID, emoji)
	if err != nil {
		h.logFailure(ctx, "add sticker", err)
		h.failDraft(ctx, b, tok, d, err)
		return
	}
	text := fmt.Sprintf(textAdded, h.Svc.ShortTitle(res.Pack.Title), res.Pack.Count, stickerbot.MaxPackStickers)
	if res.NewPack {
		text = fmt.Sprintf(textAddedNew, h.Svc.ShortTitle(res.Pack.Title))
	}
	h.show(ctx, b, d.chat, d.msg, text, tg.WithKeyboard(openKeyboard(res.Pack)))
	if res.StickerFileID == "" {
		return
	}
	del := h.st.put(draft{owner: d.owner, fileID: res.StickerFileID, setName: res.Pack.Name, chat: d.chat})
	out := h.out(b)
	if _, err := out.TrySendSticker(ctx, d.chat, res.StickerFileID, tg.WithKeyboard(oneButton(btnDelete, cbDelSticker+del))); err != nil {
		out.LogFailure(ctx, logLevel(err), "send sticker", err)
		h.st.drafts.Delete(del)
	}
}

// failDraft tells the user why a draft's action failed. When repeating may
// work and the draft had buttons, they come back.
func (h *handlers) failDraft(ctx context.Context, b *bot.Bot, tok string, d draft, err error) {
	p := explain(err)
	if !p.retry || tok == "" {
		h.show(ctx, b, d.chat, d.msg, p.text)
		return
	}
	h.st.putBack(tok, d)
	h.show(ctx, b, d.chat, d.msg, p.text, tg.WithKeyboard(draftKeyboard(tok, d)))
}

// draftKeyboard is the first choice a draft offers.
func draftKeyboard(tok string, d draft) *models.InlineKeyboardMarkup {
	switch {
	case d.image:
		return emojiKeyboard(tok)
	case d.setName != "":
		return oneButton(btnDelete, cbDelSticker+tok)
	}
	return oneButton(btnAddToMine, cbCopy+tok)
}

// staleButton answers a button whose draft is gone (used, expired, restart).
func (h *handlers) staleButton(ctx context.Context, b *bot.Bot, q *models.CallbackQuery) {
	out := h.out(b)
	out.Answer(ctx, q.ID, tg.WithToast(textDraftGone))
	if chat, msg := where(q); msg != 0 {
		out.ClearKeyboard(ctx, chat, msg)
	}
}

// logLevel is the level for a failed send: a user who blocked the bot is not
// the bot's failure.
func logLevel(err error) slog.Level {
	if tg.IsBlocked(err) {
		return slog.LevelInfo
	}
	return slog.LevelWarn
}
