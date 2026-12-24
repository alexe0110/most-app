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

	"github.com/alexe0110/most-app/internal/platform/admission"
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
		return "", explain(stickerbot.ErrFileTooLarge).text
	}
	return d.FileID, ""
}

// picture is what the bot needs of a message with an image; the file itself stays
// in Telegram.
type picture struct {
	owner, chat int64
	fileID      string
	labelled    bool     // a photo, or a file whose type names an image the bot reads
	emoji       []string // the caption, if it is emoji only
}

// onImage takes a picture that came alone.
func (h *handlers) onImage(ctx context.Context, b *bot.Bot, u *models.Update) {
	m := u.Message
	if m.From == nil {
		return
	}
	fileID, bad := imageOf(m)
	if bad == "" {
		emoji, _ := stickerbot.ParseEmoji(m.Caption) // nil: another caption, or none
		h.onPicture(ctx, b, picture{
			owner: m.From.ID, chat: m.Chat.ID, fileID: fileID,
			labelled: len(m.Photo) > 0 || imageMIMEHint(m.Document.MimeType), emoji: emoji,
		})
		return
	}
	unlock, locked := h.st.lock(ctx, m.From.ID)
	if !locked {
		return
	}
	defer unlock()
	h.st.titles.Delete(m.From.ID)
	h.st.discardImage(m.From.ID)
	h.out(b).Send(ctx, m.Chat.ID, bad)
}

// onPicture starts on one picture. Emoji in the caption make the sticker at
// once; otherwise the bot asks for the emoji, to show the preview, and offers the
// mosaic.
func (h *handlers) onPicture(ctx context.Context, b *bot.Bot, p picture) {
	unlock, locked := h.st.lock(ctx, p.owner)
	if !locked {
		return
	}
	_, then := h.startPicture(ctx, b, p)
	unlock()
	then()
}

// startPicture makes p the user's newest picture, under the dialogue lock. It
// returns the picture's token and the rest of the work, to run without the lock.
func (h *handlers) startPicture(ctx context.Context, b *bot.Bot, p picture) (string, func()) {
	d := draft{owner: p.owner, fileID: p.fileID, image: true, chat: p.chat}
	tok := h.st.beginImage(d)
	if len(p.emoji) == 0 {
		return tok, func() { h.promptImage(ctx, b, p, tok, d) }
	}
	h.st.used.Set(tok, d.owner)
	d.stage = stageCaption
	d.msg = h.out(b).Send(ctx, d.chat, textWorking)
	return tok, func() { h.addSticker(ctx, b, tok, d, p.emoji) }
}

func (h *handlers) promptImage(ctx context.Context, b *bot.Bot, p picture, tok string, d draft) {
	out := h.out(b)
	var err error
	if !p.labelled {
		u, ok := userOf(ctx, &models.User{ID: d.owner})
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
		h.logFailure(ctx, "check image", err)
	}
	// Refused a turn, the bot has not judged the file: the preview will.
	if err != nil && !admission.Rejected(err) {
		h.st.discardImage(d.owner)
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
		out.LogFailure(ctx, slog.LevelWarn, "ask emoji", err)
		return
	}
	d.msg = msg
	h.st.prompted(tok, d)
}

// onText handles plain text: a pack title or a text for the sticker the bot asked
// for, or emoji for the newest picture or album. The title goes first, whatever
// else waits. Emoji are never a text for the sticker while an album waits for them.
func (h *handlers) onText(ctx context.Context, b *bot.Bot, u *models.Update) {
	m := u.Message
	out := h.out(b)
	if m.From == nil {
		return
	}
	if strings.HasPrefix(m.Text, "/") {
		h.feedback.Drop(m.From.ID) // any command leaves the support mode, an unknown one too
		h.sendHelp(ctx, b, m.Chat.ID)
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
	tok, _ := h.st.last.Get(m.From.ID) // without one there is no draft either
	d, active := h.st.peek(tok, m.From.ID)
	a, album := h.st.typedAlbum(m.From.ID)
	emoji, parseErr := stickerbot.ParseEmoji(m.Text)
	then := func() {}
	switch {
	case active && d.stage == stageText && (!album || !stickerbot.IsEmojiText(m.Text)):
		then = h.textTyped(ctx, b, tok, d, m.Text)
	case !album && !active:
		out.Send(ctx, m.Chat.ID, textNoDraft)
	case parseErr != nil:
		out.Send(ctx, m.Chat.ID, textNotEmoji)
	case album:
		a.below = true
		h.runLater(h.startAlbum(workOf(ctx), b, a, emoji))
	default:
		d.emoji = strings.Join(emoji, " ")
		then = h.emojiTyped(ctx, b, tok, d)
	}
	unlock()
	then()
}

// emojiTyped leads the newest picture to the preview with the emoji typed for it,
// d.emoji, under the dialogue lock. It returns the rest of the work, to run
// without the lock.
func (h *handlers) emojiTyped(ctx context.Context, b *bot.Bot, tok string, d draft) (then func()) {
	if !d.stage.rendering() && !d.previewed() { // a preview stays, only its caption changes
		h.goBelow(ctx, b, &d)
	}
	render, left, ok := h.emojiChosen(ctx, b, tok, &d)
	return func() {
		if !ok {
			h.out(b).Send(ctx, d.chat, textNoDraft)
		}
		h.dropMessage(ctx, b, d.chat, left)
		if render {
			h.makePreview(ctx, b, tok, d)
		}
	}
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
	res, err := h.Svc.AddSticker(ctx, u, d.picture(), emoji)
	if err != nil {
		h.logFailure(ctx, "add sticker", err)
		if d.image {
			d.emoji = strings.Join(emoji, " ")
		}
		h.failDraft(ctx, b, tok, d, err)
		return
	}
	text := fmt.Sprintf(textAdded, h.Svc.ShortTitle(res.Pack.Title), res.Pack.Count, stickerbot.MaxPackStickers)
	if res.NewPack { // the title in full: the plan may have changed since /newpack named it
		text = fmt.Sprintf(textAddedNew, res.Pack.Title)
	}
	h.showResult(ctx, b, &d, text, openKeyboard(res.Pack))
	if res.Sticker.UniqueID == "" {
		return
	}
	added := draft{owner: d.owner, uniqueID: res.Sticker.UniqueID, setName: res.Pack.Name, undo: true, chat: d.chat}
	undo := h.st.put(added)
	ctx, cancel := replyCtx(ctx)
	defer cancel()
	out := h.out(b)
	if _, err := out.TrySendSticker(ctx, d.chat, res.Sticker.FileID, tg.WithKeyboard(draftKeyboard(undo, added))); err != nil {
		out.LogFailure(ctx, slog.LevelWarn, "send sticker", err)
		h.st.drafts.Delete(undo)
	}
}

// failDraft tells the user why a draft's action failed. When repeating may
// work and the draft had buttons, they come back.
func (h *handlers) failDraft(ctx context.Context, b *bot.Bot, tok string, d draft, err error) {
	p := h.explainTo(d.owner, err)
	waitCtx, cancel := replyCtx(ctx)
	defer cancel()
	unlock, locked := h.st.lock(waitCtx, d.owner)
	if !locked {
		h.showResult(ctx, b, &d, p.text, nil)
		return
	}
	left := 0
	defer func() { h.dropMessage(ctx, b, d.chat, left) }() // after the lock
	defer unlock()
	owner, used := h.st.used.Get(tok)
	if !p.retry || !used || owner != d.owner || (d.image && !h.st.latest(tok, d.owner)) {
		left = h.showDraft(ctx, b, &d, p.text, nil)
		return
	}
	left, _ = h.showDraftAs(ctx, b, &d, func(d draft) (string, *models.InlineKeyboardMarkup) {
		return p.text, draftKeyboard(tok, d)
	})
	h.st.putBack(tok, d)
}

// draftKeyboard is what a draft offers first and again after a failure: an
// image, the step that failed.
func draftKeyboard(tok string, d draft) *models.InlineKeyboardMarkup {
	switch {
	case d.image && d.stage == stagePreview:
		return previewKeyboard(tok, d)
	case d.image && d.stage == stageMosaic:
		return mosaicKeyboard(tok, d, nil) // it was about to be made, so there is nothing to offer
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
		text = toastDraftGone
	}
	h.out(b).Answer(ctx, q.ID, tg.WithToast(text))
}
