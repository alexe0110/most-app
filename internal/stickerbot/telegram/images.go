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
// otherwise the bot asks for the emoji, to show the preview, and offers the
// mosaic.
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
		d.stage = stageCaption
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
	tok, _ := h.st.last.Get(m.From.ID) // without one there is no draft either
	d, active := h.st.peek(tok, m.From.ID)
	switch {
	case !active:
		out.Send(ctx, m.Chat.ID, textNoDraft)
	case parseErr != nil:
		out.Send(ctx, m.Chat.ID, textNotEmoji)
	default:
		d.emoji = strings.Join(emoji, " ")
		if d.stage != stageRender && !d.photo && d.msg != 0 {
			// The status goes below the user's message, not above it.
			out.ClearKeyboard(ctx, d.chat, d.msg)
			d.msg = 0
		}
		render, ok := h.emojiChosen(ctx, b, tok, &d)
		unlock()
		if !ok {
			out.Send(ctx, m.Chat.ID, textNoDraft)
		}
		if render {
			h.makePreview(ctx, b, tok, d)
		}
		return
	}
	unlock()
}

// addSticker runs AddSticker for a draft whose status message (d.msg) already
// says the bot is working, and puts the result there. If it is certain which
// sticker of the pack is the new one, it follows as a message with an undo
// button, even if the update expired meanwhile. tok is the draft's token, to
// bring its buttons back after a failure worth retrying; the draft is restored
// only while it remains current.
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
	h.showDraft(ctx, b, &d, text, openKeyboard(res.Pack))
	if res.Sticker.UniqueID == "" {
		return
	}
	added := draft{owner: d.owner, uniqueID: res.Sticker.UniqueID, setName: res.Pack.Name, undo: true, chat: d.chat}
	undo := h.st.put(added)
	ctx, cancel := replyCtx(ctx)
	defer cancel()
	out := h.out(b)
	if _, err := out.TrySendSticker(ctx, d.chat, res.Sticker.FileID, tg.WithKeyboard(draftKeyboard(undo, added))); err != nil {
		out.LogFailure(ctx, logLevel(err), "send sticker", err)
		h.st.drafts.Delete(undo)
	}
}

// failDraft tells the user why a draft's action failed. When repeating may
// work and the draft had buttons, they come back.
func (h *handlers) failDraft(ctx context.Context, b *bot.Bot, tok string, d draft, err error) {
	p := explain(err)
	waitCtx, cancel := replyCtx(ctx)
	defer cancel()
	unlock, locked := h.st.lock(waitCtx, d.owner)
	if !locked {
		h.showDraft(ctx, b, &d, p.text, nil)
		return
	}
	defer unlock()
	owner, used := h.st.used.Get(tok)
	if !p.retry || !used || owner != d.owner || (d.image && !h.st.latest(tok, d.owner)) {
		h.showDraft(ctx, b, &d, p.text, nil)
		return
	}
	h.showDraftAs(ctx, b, &d, func(d draft) (string, *models.InlineKeyboardMarkup) { return p.text, draftKeyboard(tok, d) })
	h.st.putBack(tok, d)
}

// draftKeyboard is what a draft offers first and again after a failure: an
// image, the step that failed.
func draftKeyboard(tok string, d draft) *models.InlineKeyboardMarkup {
	switch {
	case d.image && d.stage == stagePreview:
		return previewKeyboard(tok, d)
	case d.image:
		again := cbRetryView
		if d.stage == stageCaption {
			again = cbRetryEmoji
		}
		retry := []models.InlineKeyboardButton{button(btnRetry, again+tok)}
		return keyboard(append([][]models.InlineKeyboardButton{retry}, emojiKeyboard(tok).InlineKeyboard...)...)
	case d.undo:
		return oneButton(btnUndo, cbDelSticker+tok)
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
