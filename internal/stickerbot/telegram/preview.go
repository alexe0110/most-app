package telegram

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// onEmojiButton takes the emoji the user picked for the image.
func (h *handlers) onEmojiButton(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, rest string) {
	tok, emoji, ok := parseEmojiData(rest)
	if !ok {
		h.out(b).Answer(ctx, q.ID)
		return
	}
	h.previewWith(ctx, b, q, tok, emoji)
}

// onRetryPreview makes the preview again with the emoji chosen before.
func (h *handlers) onRetryPreview(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, tok string) {
	h.previewWith(ctx, b, q, tok, "")
}

// previewWith leads a button to the preview; an empty emoji keeps the draft's.
func (h *handlers) previewWith(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, tok, emoji string) {
	unlock, locked := h.st.lock(ctx, q.From.ID)
	if !locked {
		return
	}
	d, ok := h.st.peek(tok, q.From.ID)
	if emoji != "" {
		d.emoji = emoji
	}
	render := false
	if ok = ok && d.image && d.emoji != ""; ok {
		render, ok = h.emojiChosen(ctx, b, tok, &d)
	}
	unlock()
	if !ok {
		h.staleButton(ctx, b, q, tok, true)
		return
	}
	h.answerSoon(ctx, b, q)
	if render {
		h.makePreview(ctx, b, tok, d)
	}
}

// answerSoon stops the button's spinner, within replyBudget: the render that
// follows must not wait for a hanging call.
func (h *handlers) answerSoon(ctx context.Context, b *bot.Bot, q *models.CallbackQuery) {
	ctx, cancel := context.WithTimeout(ctx, replyBudget)
	defer cancel()
	h.out(b).Answer(ctx, q.ID)
}

// emojiChosen moves an image with a new d.emoji on, under the dialogue lock.
// The picture does not depend on the emoji: a preview on the screen gets a new
// caption, and one being made will show the emoji the draft has by then. Only
// without either render is true: the caller unlocks and calls makePreview. ok
// is false if the preview being made has just been given up, and the draft with
// it.
func (h *handlers) emojiChosen(ctx context.Context, b *bot.Bot, tok string, d *draft) (render, ok bool) {
	if d.stage == stageRender {
		return false, h.st.setEmoji(tok, *d)
	}
	d.change()
	if d.photo {
		d.stage = stagePreview
		h.showDraftAs(ctx, b, d, func(d draft) (string, *models.InlineKeyboardMarkup) {
			return previewCaption(d), previewKeyboard(tok, d)
		})
	} else {
		h.showDraft(ctx, b, d, textPreviewWorking, nil)
		d.stage, render = stageRender, true
	}
	h.st.prompted(tok, *d)
	return render, true
}

// makePreview renders the sticker and shows it in place of d's message.
func (h *handlers) makePreview(ctx context.Context, b *bot.Bot, tok string, d draft) {
	u, ok := userOf(ctx, &models.User{ID: d.owner})
	if !ok {
		return
	}
	p, err := h.Svc.PreviewSticker(ctx, u, d.fileID)
	if err != nil {
		h.logFailure(ctx, "preview sticker", err)
	}
	if h.showPreview(ctx, b, tok, d, p, err) {
		h.dropStatus(ctx, b, d)
	}
}

// showPreview shows a finished render, or why there is none (err). The render
// ran without the dialogue lock and counts only if the draft still waits for it:
// a new image, a cancel, a mosaic or deleted data leave it nothing to show. It
// reports whether d's status message is left over; the caller deletes it after
// the lock, which the user's next action may be waiting for.
func (h *handlers) showPreview(ctx context.Context, b *bot.Bot, tok string, d draft, p stickerbot.Preview, err error) bool {
	waitCtx, cancel := replyCtx(ctx)
	defer cancel()
	unlock, locked := h.st.lock(waitCtx, d.owner)
	if !locked {
		// Nobody else would end this stage: the user starts over with the picture.
		if !h.st.endRender(tok, d.revision) {
			return true
		}
		h.showDraft(ctx, b, &d, textFailed, nil)
		return false
	}
	defer unlock()
	cur, ok := h.st.peek(tok, d.owner)
	switch {
	case !ok || cur.revision != d.revision:
		return true
	case err != nil:
		h.previewFailed(ctx, b, tok, cur, err)
		return false
	}
	cur.transparent = p.Transparent
	return h.sendPreview(ctx, b, tok, cur, p.PNG)
}

// previewFailed explains why there is no preview. Nothing was added; the emoji
// buttons come back if another try may work.
func (h *handlers) previewFailed(ctx context.Context, b *bot.Bot, tok string, d draft, err error) {
	p := h.explainTo(d.owner, err)
	if !p.retry {
		h.st.discardImage(d.owner)
		h.showDraft(ctx, b, &d, p.text, nil)
		return
	}
	d.stage = stageEmoji
	h.showDraft(ctx, b, &d, p.text, draftKeyboard(tok, d))
	h.st.prompted(tok, d)
}

// photoBudget is the photo's part of replyBudget. The rest is kept for the text
// that replaces a photo Telegram did not take.
const photoBudget = 7 * time.Second

// sendPreview sends the photo and reports whether it stands in place of the
// status message, which is then left over. It runs under the dialogue lock, for
// at most replyBudget with the text that may replace the photo: so the photo
// never comes after the screen of a newer choice, and a tap on its buttons
// waits until the draft knows it. A photo Telegram did not take, or may not
// have taken, gives way to a text with the same choice. The buttons of a photo
// that did arrive then act on the same draft, until the choice changes.
func (h *handlers) sendPreview(ctx context.Context, b *bot.Bot, tok string, d draft, png []byte) bool {
	ctx, cancel := replyCtx(ctx)
	defer cancel()
	out := h.out(b)
	shown := d
	shown.stage, shown.photo = stagePreview, true
	photoCtx, cancelPhoto := context.WithTimeout(ctx, photoBudget)
	defer cancelPhoto()
	id, err := out.TrySendPhoto(photoCtx, d.chat, png, previewCaption(shown), tg.WithKeyboard(previewKeyboard(tok, shown)))
	switch {
	case tg.IsBlocked(err):
		out.LogFailure(ctx, slog.LevelInfo, "send preview", err)
		h.st.discardImage(d.owner)
		return false
	case err != nil:
		out.LogFailure(ctx, slog.LevelWarn, "send preview", err)
		text := textPreviewUnsure
		if tg.IsRefusal(err) {
			text = textPreviewRefused
		}
		d.stage = stagePreview
		d.msg = h.showBy(ctx, b, d.chat, d.msg, fmt.Sprintf(text, d.emoji), tg.WithKeyboard(previewKeyboard(tok, d)))
		h.st.prompted(tok, d)
		return false
	}
	shown.msg = id
	h.st.prompted(tok, shown)
	return true
}

// dropStatus deletes the message that said the preview was being made. It has
// no buttons, so a failure leaves nothing to press.
func (h *handlers) dropStatus(ctx context.Context, b *bot.Bot, d draft) {
	if d.msg == 0 {
		return
	}
	ctx, cancel := replyCtx(ctx)
	defer cancel()
	out := h.out(b)
	out.LogFailure(ctx, slog.LevelWarn, "delete preview status", out.TryDelete(ctx, d.chat, d.msg))
}

// previewCaption asks about the sticker. The white places are named only under
// the photo that shows them.
func previewCaption(d draft) string {
	text := fmt.Sprintf(textPreview, d.emoji)
	if d.photo && d.transparent {
		text += textPreviewWhite
	}
	return text
}

// onAdd adds the previewed sticker. Its button names the choice it was drawn
// for: one left on a message with another emoji adds nothing.
func (h *handlers) onAdd(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, rest string) {
	tok, revision, ok := parseAddData(rest)
	if !ok {
		h.out(b).Answer(ctx, q.ID)
		return
	}
	h.addImage(ctx, b, q, tok, func(d draft) bool { return d.stage == stagePreview && d.revision == revision })
}

// onRetryEmoji adds an image whose emoji came in the caption once more.
func (h *handlers) onRetryEmoji(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, tok string) {
	h.addImage(ctx, b, q, tok, func(d draft) bool { return d.stage == stageCaption })
}

// addImage adds the image with the emoji its draft has. The tap uses the draft
// up, so a second one adds nothing.
func (h *handlers) addImage(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, tok string, allow func(draft) bool) {
	unlock, locked := h.st.lock(ctx, q.From.ID)
	if !locked {
		return
	}
	var emoji []string
	d, ok := h.st.take(tok, q.From.ID, func(d draft) bool {
		var err error
		emoji, err = stickerbot.ParseEmoji(d.emoji)
		return err == nil && d.image && allow(d)
	})
	if !ok {
		h.staleButton(ctx, b, q, tok, true)
		unlock()
		return
	}
	h.out(b).Answer(ctx, q.ID)
	h.showDraft(ctx, b, &d, textWorking, nil)
	unlock()
	h.addSticker(ctx, b, tok, d, emoji)
}

// onImageCancel ends the choice for the image; nothing is added.
func (h *handlers) onImageCancel(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, tok string) {
	unlock, locked := h.st.lock(ctx, q.From.ID)
	if !locked {
		return
	}
	defer unlock()
	d, ok := h.st.takeImage(tok, q.From.ID)
	if !ok {
		h.staleButton(ctx, b, q, tok, true)
		return
	}
	h.st.discardImage(q.From.ID)
	h.out(b).Answer(ctx, q.ID)
	h.showDraft(ctx, b, &d, textImageCancel, nil)
}
