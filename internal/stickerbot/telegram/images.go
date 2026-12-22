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
	if m.From == nil {
		return
	}
	out := h.out(b)
	unlock, locked := h.st.lock(ctx, m.From.ID)
	if !locked {
		return
	}
	fileID, bad := imageOf(m)
	if bad != "" {
		h.st.titles.Delete(m.From.ID)
		h.st.discardImage(m.From.ID)
		out.Send(ctx, m.Chat.ID, bad)
		unlock()
		return
	}
	d := draft{owner: m.From.ID, fileID: fileID, image: true, chat: m.Chat.ID}
	tok := h.st.beginImage(d)
	if emoji, err := stickerbot.ParseEmoji(m.Caption); err == nil {
		h.st.used.Set(tok, d.owner)
		d.msg = out.Send(ctx, m.Chat.ID, textWorking)
		unlock()
		h.addSticker(ctx, b, tok, d, emoji)
		return
	}
	unlock()
	h.promptImage(ctx, b, m, tok, d)
}

func (h *handlers) promptImage(ctx context.Context, b *bot.Bot, m *models.Message, tok string, d draft) {
	out := h.out(b)
	var err error
	if len(m.Photo) == 0 && !imageMIMEHint(m.Document.MimeType) {
		u, ok := userOf(ctx, m.From)
		if !ok {
			return
		}
		err = h.Svc.CheckImage(ctx, u, d.fileID)
	}
	unlock, locked := h.st.lock(ctx, d.owner)
	if !locked {
		return
	}
	defer unlock()
	if !h.st.latest(tok, d.owner) {
		return
	}
	if err != nil {
		h.st.discardImage(d.owner)
		h.logFailure(ctx, "check image", err)
		text := explain(err).text
		if errors.Is(err, stickerbot.ErrUnsupportedImage) {
			text = textNotImage
		}
		out.Send(ctx, d.chat, text)
		return
	}
	msg, err := out.TrySend(ctx, d.chat, textAskEmoji, tg.WithKeyboard(emojiKeyboard(tok)))
	if err != nil {
		h.st.discardImage(d.owner)
		out.LogFailure(ctx, logLevel(err), "ask emoji", err)
		return
	}
	d.msg = msg
	h.st.prompted(tok, d)
}

// onEmojiButton makes the sticker with the emoji the user picked.
func (h *handlers) onEmojiButton(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, rest string) {
	out := h.out(b)
	tok, emoji, ok := parseEmojiData(rest)
	if !ok {
		out.Answer(ctx, q.ID)
		return
	}
	h.applyImageEmoji(ctx, b, q, tok, []string{emoji})
}

func (h *handlers) onRetryEmoji(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, tok string) {
	h.applyImageEmoji(ctx, b, q, tok, nil)
}

func (h *handlers) applyImageEmoji(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, tok string, emoji []string) {
	out := h.out(b)
	unlock, locked := h.st.lock(ctx, q.From.ID)
	if !locked {
		return
	}
	d, ok := h.st.take(tok, q.From.ID, func(d draft) bool {
		if !d.image {
			return false
		}
		if emoji != nil {
			return true
		}
		var err error
		emoji, err = stickerbot.ParseEmoji(d.emoji)
		return err == nil
	})
	if !ok {
		h.staleButton(ctx, b, q, tok, true)
		unlock()
		return
	}
	out.Answer(ctx, q.ID)
	d.msg = h.show(ctx, b, d.chat, d.msg, textWorking)
	unlock()
	h.addSticker(ctx, b, tok, d, emoji)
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
	unlock, locked := h.st.lock(ctx, m.From.ID)
	if !locked {
		return
	}
	if w, ok := h.st.titles.Get(m.From.ID); ok {
		if stickerbot.IsEmojiText(m.Text) {
			out.Send(ctx, m.Chat.ID, w.prompt, tg.WithKeyboard(titleCancelKeyboard(w.tok)))
		} else {
			h.st.titles.Delete(m.From.ID)
			h.setTitle(ctx, b, m, w)
		}
		unlock()
		return
	}
	emoji, parseErr := stickerbot.ParseEmoji(m.Text)
	p, has := h.st.last.Get(m.From.ID)
	d, active := h.st.peek(p.tok, m.From.ID)
	switch {
	case !has || !active || d.msg == 0:
		out.Send(ctx, m.Chat.ID, textNoDraft)
	case parseErr != nil:
		out.Send(ctx, m.Chat.ID, textNotEmoji)
	default:
		d, active = h.st.takeImage(p.tok, m.From.ID)
		if !active {
			out.Send(ctx, m.Chat.ID, textNoDraft)
			break
		}
		out.ClearKeyboard(ctx, p.chat, p.msg)
		d.chat, d.msg = m.Chat.ID, out.Send(ctx, m.Chat.ID, textWorking)
		unlock()
		h.addSticker(ctx, b, p.tok, d, emoji)
		return
	}
	unlock()
}

// addSticker runs AddSticker for a draft whose status message (d.msg) already
// says the bot is working, and puts the result there. The new sticker follows
// as a message with a delete button, so a wrong one is undone in a tap. tok is
// the draft's token, to bring its buttons back after a failure worth retrying;
// the draft is restored only while it remains current.
func (h *handlers) addSticker(ctx context.Context, b *bot.Bot, tok string, d draft, emoji []string) {
	u, ok := userOf(ctx, &models.User{ID: d.owner})
	if !ok {
		return
	}
	res, err := h.Svc.AddSticker(ctx, u, d.fileID, emoji)
	if err != nil {
		h.logFailure(ctx, "add sticker", err)
		if d.image {
			d.emoji = strings.Join(emoji, " ")
		}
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
	waitCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), replyBudget)
	defer cancel()
	unlock, locked := h.st.lock(waitCtx, d.owner)
	if !locked {
		h.show(ctx, b, d.chat, d.msg, p.text)
		return
	}
	defer unlock()
	owner, used := h.st.used.Get(tok)
	if !p.retry || !used || owner != d.owner || (d.image && !h.st.latest(tok, d.owner)) {
		h.show(ctx, b, d.chat, d.msg, p.text)
		return
	}
	d.msg = h.show(ctx, b, d.chat, d.msg, p.text, tg.WithKeyboard(draftKeyboard(tok, d)))
	h.st.putBack(tok, d)
}

// draftKeyboard is the first choice a draft offers.
func draftKeyboard(tok string, d draft) *models.InlineKeyboardMarkup {
	switch {
	case d.image:
		kb := emojiKeyboard(tok)
		if d.emoji != "" {
			kb.InlineKeyboard = append([][]models.InlineKeyboardButton{{button(btnRetry, cbRetryEmoji+tok)}}, kb.InlineKeyboard...)
		}
		return kb
	case d.cover:
		return keyboard(
			[]models.InlineKeyboardButton{button(btnMakeCover, cbCoverSticker+tok)},
			[]models.InlineKeyboardButton{button(btnDelete, cbDelSticker+tok)},
		)
	case d.setName != "":
		return oneButton(btnDelete, cbDelSticker+tok)
	}
	return oneButton(btnAddToMine, cbCopy+tok)
}

// staleButton never edits the message: the callback may refer to a screen
// since replaced by a successful mutation or another active choice.
func (h *handlers) staleButton(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, tok string, image bool) {
	text := textActionGone
	_, used := h.st.used.Get(tok)
	_, active := h.st.drafts.Get(tok)
	if image && !used && !active {
		text = textDraftGone
	}
	h.out(b).Answer(ctx, q.ID, tg.WithToast(text))
}

// logLevel is the level for a failed send: a user who blocked the bot is not
// the bot's failure.
func logLevel(err error) slog.Level {
	if tg.IsBlocked(err) {
		return slog.LevelInfo
	}
	return slog.LevelWarn
}
