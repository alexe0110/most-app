package telegram

import (
	"cmp"
	"context"
	"errors"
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
	render, left := false, 0
	if ok = ok && d.image && d.emoji != ""; ok {
		render, left, ok = h.emojiChosen(ctx, b, tok, &d)
	}
	unlock()
	if !ok {
		h.staleButton(ctx, b, q, tok, true)
		return
	}
	h.answerSoon(ctx, b, q)
	h.dropMessage(ctx, b, d.chat, left)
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
// The picture does not depend on the emoji: a preview being made will show the
// one the draft has by then, otherwise it is as in toPreview. ok is false if the
// preview being made has just been given up, and the draft with it.
func (h *handlers) emojiChosen(ctx context.Context, b *bot.Bot, tok string, d *draft) (render bool, left int, ok bool) {
	if d.stage == stageRender {
		return false, 0, h.st.setChoice(tok, *d)
	}
	render, left = h.toPreview(ctx, b, tok, d)
	return render, left, true
}

// toPreview leads an image to the preview of its emoji and look, under the
// dialogue lock. A photo with this very look only gets a new caption. Without one
// render is true: the caller unlocks and calls makePreview. left is the photo
// left behind, for the caller to delete then.
func (h *handlers) toPreview(ctx context.Context, b *bot.Bot, tok string, d *draft) (render bool, left int) {
	d.change()
	if d.previewed() {
		d.stage = stagePreview
		left, _ = h.showDraftAs(ctx, b, d, func(d draft) (string, *models.InlineKeyboardMarkup) {
			return previewCaption(d), previewKeyboard(tok, d)
		})
	} else {
		left = h.showSticker(ctx, b, d, textPreviewWorking, nil)
		d.stage, render = stageRender, true
	}
	h.st.prompted(tok, *d)
	return render, left
}

// makePreview renders the sticker and shows it in place of d's message.
func (h *handlers) makePreview(ctx context.Context, b *bot.Bot, tok string, d draft) {
	u, ok := userOf(ctx, &models.User{ID: d.owner})
	if !ok {
		return
	}
	p, err := h.Svc.PreviewSticker(ctx, u, d.picture())
	if err != nil {
		h.logFailure(ctx, "preview sticker", err)
	}
	left := h.showRender(ctx, b, tok, d, func(cur draft) int {
		if err != nil {
			return h.previewFailed(ctx, b, tok, cur, err)
		}
		cur.stage, cur.transparent = stagePreview, p.Transparent
		if cur.style == (stickerbot.Style{}) { // the first preview always; a decorated one may have no edge left
			cur.cutOut = p.CutOut
		}
		return h.sendPreview(ctx, b, tok, cur, stickerPreview(tok, p.PNG))
	})
	h.dropMessage(ctx, b, d.chat, left)
}

// showRender shows a finished render, or why there is none, by show. The render
// ran without the dialogue lock and counts only if the draft still waits for it:
// a new image, a cancel, a mosaic or deleted data leave it nothing to show but
// its status, d's message. It returns the message left over, as show does; the
// caller deletes it after the lock, which the user's next action may be waiting
// for.
func (h *handlers) showRender(ctx context.Context, b *bot.Bot, tok string, d draft, show func(draft) (left int)) int {
	waitCtx, cancel := replyCtx(ctx)
	defer cancel()
	unlock, locked := h.st.lock(waitCtx, d.owner)
	if !locked {
		// Nobody else would end this stage: the user starts over with the picture.
		if !h.st.endRender(tok, d.revision) {
			return d.msg
		}
		h.showResult(ctx, b, &d, textFailed, nil)
		return 0
	}
	defer unlock()
	cur, ok := h.st.peek(tok, d.owner)
	if !ok || cur.revision != d.revision {
		return d.msg
	}
	return show(cur)
}

// previewFailed explains why there is no preview. Nothing was added; the emoji
// buttons come back if another try may work. Without room for the text the bot
// waits for another one, and the look is again that of the last preview.
func (h *handlers) previewFailed(ctx context.Context, b *bot.Bot, tok string, d draft, err error) (left int) {
	p := h.explainTo(d.owner, err)
	var kb *models.InlineKeyboardMarkup
	switch {
	case errors.Is(err, stickerbot.ErrTextDoesNotFit):
		d.stage, d.style = stageText, d.drawn
		kb = textKeyboard(tok)
	case p.retry:
		d.stage = stageEmoji
		kb = draftKeyboard(tok, d)
	default:
		h.st.discardImage(d.owner)
		return h.showDraft(ctx, b, &d, p.text, nil)
	}
	left = h.showDraft(ctx, b, &d, p.text, kb)
	h.st.prompted(tok, d)
	return left
}

// photoBudget is the photo's part of replyBudget. The rest is kept for the text
// that replaces a photo Telegram did not take.
const photoBudget = 7 * time.Second

// preview is a picture with a choice under it.
type preview struct {
	png   []byte
	photo photoKind
	// screen is the choice for a draft: under the photo (err is nil) or in the
	// text that stands for it and says why (err is Telegram's).
	screen func(d draft, err error) (string, *models.InlineKeyboardMarkup)
}

// stickerPreview shows a sticker before it is added.
func stickerPreview(tok string, png []byte) preview {
	return preview{png: png, photo: stickerPhoto, screen: func(d draft, err error) (string, *models.InlineKeyboardMarkup) {
		text := previewCaption(d)
		switch {
		case tg.IsRefusal(err):
			text = fmt.Sprintf(textPreviewRefused, d.emoji)
		case err != nil:
			text = fmt.Sprintf(textPreviewUnsure, d.emoji)
		}
		return text, previewKeyboard(tok, d)
	}}
}

// sendPreview shows the photo and returns the message a new one stands in for:
// the status, or a photo that could not be replaced in place. It runs under the
// dialogue lock, for at most replyBudget with the text that may replace the
// photo: so the photo never comes after the screen of a newer choice, and a tap
// on its buttons waits until the draft knows it. A photo Telegram did not take,
// or may not have taken, gives way to a text with the same choice. The buttons
// of a photo that did arrive then act on the same draft, until the choice
// changes.
func (h *handlers) sendPreview(ctx context.Context, b *bot.Bot, tok string, d draft, p preview) (left int) {
	ctx, cancel := replyCtx(ctx)
	defer cancel()
	out := h.out(b)
	shown, err := h.showPhoto(ctx, b, d, p)
	switch {
	case tg.IsBlocked(err):
		out.LogFailure(ctx, slog.LevelInfo, "send preview", err)
		h.st.discardImage(d.owner)
		return 0
	case err != nil:
		out.LogFailure(ctx, slog.LevelWarn, "send preview", err)
		shown = d
		if d.photo != noPhoto { // it cannot become a text
			shown.photo, shown.msg = noPhoto, 0
		}
		text, kb := p.screen(shown, err)
		shown.msg = h.showBy(ctx, b, d.chat, shown.msg, text, tg.WithKeyboard(kb))
		if shown.msg == 0 && d.photo != noPhoto {
			// Nothing was shown: the draft keeps its message, which may have got
			// the new photo after all.
			shown.photo, shown.msg = p.photo, d.msg
			if p.photo == stickerPhoto { // which look it has matters
				shown.photo = unsurePhoto
			}
		}
	}
	if p.photo == stickerPhoto && shown.photo != unsurePhoto {
		shown.drawn = d.style
	}
	if shown.msg != d.msg {
		shown.lowest = true
		left, shown.left = cmp.Or(d.msg, d.left), 0
	}
	h.st.prompted(tok, shown)
	return left
}

// showPhoto puts the photo of p in place of the one on d's message, or sends it
// as a new message if there is none or it cannot be replaced, within
// photoBudget. It returns the draft with that photo.
func (h *handlers) showPhoto(ctx context.Context, b *bot.Bot, d draft, p preview) (draft, error) {
	ctx, cancel := context.WithTimeout(ctx, photoBudget)
	defer cancel()
	out := h.out(b)
	shown := d
	shown.photo = p.photo
	text, kb := p.screen(shown, nil)
	if d.photo != noPhoto {
		err := out.TryEditPhoto(ctx, d.chat, d.msg, p.png, text, tg.WithKeyboard(kb))
		if err == nil || tg.IsBlocked(err) {
			return shown, err
		}
		if !tg.IsMessageGone(err) {
			out.LogFailure(ctx, slog.LevelWarn, "replace preview", err)
		}
	}
	var err error
	shown.msg, err = out.TrySendPhoto(ctx, d.chat, p.png, text, tg.WithKeyboard(kb))
	return shown, err
}

// dropMessage deletes a message the chat no longer needs: the status of a
// preview, which has no buttons, a photo that could not become the next screen,
// or a mosaic without its emoji. If it stays, what its buttons may still do is
// up to the draft.
func (h *handlers) dropMessage(ctx context.Context, b *bot.Bot, chat int64, msg int) {
	if msg == 0 {
		return
	}
	ctx, cancel := replyCtx(ctx)
	defer cancel()
	out := h.out(b)
	if err := out.TryDelete(ctx, chat, msg); !tg.IsMessageGone(err) {
		out.LogFailure(ctx, slog.LevelWarn, "delete replaced message", err)
	}
}

// previewCaption asks about the sticker. The places in the color of the
// background are named only under the photo that shows them.
func previewCaption(d draft) string {
	text := fmt.Sprintf(textPreview, d.emoji)
	switch {
	case d.photo != stickerPhoto || !d.transparent:
		return text
	case d.style.Tinted():
		return text + textPreviewTinted
	}
	return text + textPreviewWhite
}

// onAdd adds the previewed sticker. Its button names the choice it was drawn
// for: one left on a message with another emoji adds nothing.
func (h *handlers) onAdd(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, rest string) {
	tok, revision, ok := parseRevisionData(rest)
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
	left := h.showDraft(ctx, b, &d, textWorking, nil)
	unlock()
	h.dropMessage(ctx, b, d.chat, left)
	h.addSticker(ctx, b, tok, d, emoji)
}

// onImageCancel ends the choice for the image; nothing is added.
func (h *handlers) onImageCancel(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, tok string) {
	unlock, locked := h.st.lock(ctx, q.From.ID)
	if !locked {
		return
	}
	d, ok := h.st.takeImage(tok, q.From.ID)
	if !ok {
		h.staleButton(ctx, b, q, tok, true)
		unlock()
		return
	}
	h.st.discardImage(q.From.ID)
	h.out(b).Answer(ctx, q.ID)
	left := h.showSticker(ctx, b, &d, textImageCancel, nil)
	unlock()
	h.dropMessage(ctx, b, d.chat, left)
}
