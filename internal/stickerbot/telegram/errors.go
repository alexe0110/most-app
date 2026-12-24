package telegram

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// problem is what to tell the user about a failed use case, and whether the
// same attempt may work if repeated (then the draft's buttons stay).
type problem struct {
	text  string
	retry bool
}

// explain picks the user's text for an error. One that classify does not know is
// a failure of the bot or Telegram: the user may try again.
func explain(err error) problem {
	if p, ok := classify(err); ok {
		return p
	}
	return problem{textFailed, true}
}

// known reports an error that classify names: it is the user's input or a
// Telegram limit, not a failure worth an error log.
func known(err error) bool {
	_, ok := classify(err)
	return ok
}

// classify finds the problem behind an error of the domain or of the media
// budget; ok is false for any other error.
func classify(err error) (p problem, ok bool) {
	var rl *stickerbot.RateLimitedError
	var missing *stickerbot.MissingGlyphsError
	switch {
	// The unconfirmed errors go first: they also wrap the call's own failure, and
	// a pending mosaic wraps ErrSetUnconfirmed. Repeating could make the sticker
	// or the set twice, or delete two stickers, so no retry buttons.
	case errors.Is(err, stickerbot.ErrMosaicPending):
		return problem{textMosaicPending, false}, true
	case errors.Is(err, stickerbot.ErrUnconfirmed):
		return problem{textUnconfirmed, false}, true
	case errors.Is(err, stickerbot.ErrSetUnconfirmed):
		return problem{textSetUnconfirmed, false}, true
	case errors.Is(err, stickerbot.ErrDeleteUnconfirmed):
		return problem{textDeleteUnconfirmed, false}, true
	// A cover may be set again and again, so its buttons stay.
	case errors.Is(err, stickerbot.ErrCoverUnconfirmed):
		return problem{textCoverUnconfirmed, true}, true
	case errors.Is(err, stickerbot.ErrCoverRejected):
		return problem{textCoverRejected, true}, true
	case errors.Is(err, stickerbot.ErrCoverKind):
		return problem{textCoverKind, false}, true
	case errors.Is(err, stickerbot.ErrSetChanged):
		return problem{textSetChanged, false}, true
	case errors.Is(err, stickerbot.ErrTitleRejected):
		return problem{textTitleRejected, false}, true
	case errors.Is(err, stickerbot.ErrSameTitle):
		return problem{textSameTitle, false}, true
	case errors.As(err, &rl):
		return problem{fmt.Sprintf(textRateLimited, waitText(rl.RetryAfter)), true}, true
	case errors.Is(err, admission.ErrUserBusy):
		return problem{textUserBusy, true}, true
	case admission.Rejected(err):
		return problem{textMediaBusy, true}, true
	case errors.Is(err, stickerbot.ErrFileTooLarge):
		return problem{fmt.Sprintf(textFileTooLarge, fileLimit()), false}, true
	case errors.Is(err, stickerbot.ErrUnsupportedImage):
		return problem{textBadImage, false}, true
	case errors.Is(err, stickerbot.ErrImageTooLarge):
		return problem{fmt.Sprintf(textHugeImage, pixelLimit()), false}, true
	case errors.Is(err, stickerbot.ErrBadEmoji):
		return problem{textBadEmojiTg, true}, true
	case errors.Is(err, stickerbot.ErrTextTooLong):
		return problem{fmt.Sprintf(textTextTooLong, textLimit()), false}, true
	case errors.As(err, &missing):
		return problem{missingText(missing.Runes), false}, true
	case errors.Is(err, stickerbot.ErrTextDoesNotFit):
		return problem{textTextNoRoom, false}, true
	// The preview is shown again for these two; the text is for when it cannot be.
	case errors.Is(err, stickerbot.ErrMosaicLimit):
		return problem{fmt.Sprintf(textMosaicLimit, stickerbot.FreeMosaics, days(stickerbot.FreeWindow)), false}, true
	case errors.Is(err, stickerbot.ErrTermsChanged):
		return problem{textMosaicUnasked, false}, true
	case errors.Is(err, stickerbot.ErrStickerCopies):
		return problem{textCopies, false}, true
	case errors.Is(err, stickerbot.ErrStickerGone):
		return problem{textStickerGone, false}, true
	// The user deleted their data while the mosaic was being made, the picture's
	// draft with it. Before ErrNotFound, which it may wrap: no pack is missing.
	case errors.Is(err, stickerbot.ErrUseGone):
		return problem{textDraftGone, false}, true
	case errors.Is(err, stickerbot.ErrNotFound), errors.Is(err, stickerbot.ErrSetGone):
		return problem{textPackGone, false}, true
	}
	return problem{}, false
}

// mosaicRefused reports that a mosaic cannot be made on the terms its preview
// named: there is nothing left for it, or only something dearer.
func mosaicRefused(err error) bool {
	return errors.Is(err, stickerbot.ErrMosaicLimit) || errors.Is(err, stickerbot.ErrTermsChanged)
}

// explainTo is explain for the user's own work on an image. The media budget
// gives a user one operation at a time, so while their album is being added the
// refusal is about that album, not about a busy bot.
func (h *handlers) explainTo(user int64, err error) problem {
	p := explain(err)
	if errors.Is(err, admission.ErrUserBusy) && h.st.adding(user) {
		p.text = textAlbumBusy
	}
	return p
}

// logFailure logs a failed use case once: an unknown error, a set left
// without a pack or a set whose outcome is unknown (they need a person,
// whatever the cause) at Error, a mosaic left to MosaicRecovery, an unconfirmed
// add or delete of a sticker, a refused title and a cover that was refused or
// left unconfirmed at Warn, the rest at Info.
// Content and file ids are never logged.
func (h *handlers) logFailure(ctx context.Context, what string, err error) {
	level := slog.LevelInfo
	switch {
	case errors.Is(err, stickerbot.ErrMosaicPending): // first: it wraps ErrSetUnconfirmed
		level = slog.LevelWarn
	case errors.Is(err, stickerbot.ErrOrphanSet), errors.Is(err, stickerbot.ErrSetUnconfirmed),
		!known(err) && !errors.Is(err, context.Canceled):
		level = slog.LevelError
	case errors.Is(err, stickerbot.ErrUnconfirmed), errors.Is(err, stickerbot.ErrDeleteUnconfirmed),
		errors.Is(err, stickerbot.ErrCoverUnconfirmed),
		errors.Is(err, stickerbot.ErrCoverRejected), errors.Is(err, stickerbot.ErrTitleRejected):
		level = slog.LevelWarn
	}
	h.Log.Log(ctx, level, what, "err", err)
}

// replyBudget bounds how long a reply may take once a use case is done,
// waiting out a 429 included.
const replyBudget = 10 * time.Second

// replyCtx is a context for a reply: it keeps ctx's values, not its
// cancellation, and ends after replyBudget. The outcome of a use case is shown
// even if the update expired meanwhile.
func replyCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), replyBudget)
}

// show is showBy detached from the update, within replyBudget.
func (h *handlers) show(ctx context.Context, b *bot.Bot, chat int64, msg int, text string, opts ...tg.MsgOpt) int {
	ctx, cancel := replyCtx(ctx)
	defer cancel()
	return h.showBy(ctx, b, chat, msg, text, opts...)
}

// showBy puts text on the message msg of chat, or sends it as a new message
// when there is none or the edit fails, and returns the id of the message that
// shows it (msg if nothing does). A user who blocked the bot gets nothing. The
// use case is never repeated.
func (h *handlers) showBy(ctx context.Context, b *bot.Bot, chat int64, msg int, text string, opts ...tg.MsgOpt) int {
	if msg != 0 && h.edit(ctx, b, chat, msg, text, opts...) {
		return msg
	}
	if id := h.out(b).Send(ctx, chat, text, opts...); id != 0 {
		return id
	}
	return msg
}

// edit edits a message and reports whether that settles it: the message shows
// the text, or the user blocked the bot. A 429 is waited out once if it fits
// ctx's deadline.
func (h *handlers) edit(ctx context.Context, b *bot.Bot, chat int64, msg int, text string, opts ...tg.MsgOpt) bool {
	out := h.out(b)
	err := editWaiting(ctx, out, chat, msg, text, opts...)
	switch {
	case err == nil:
		return true
	case tg.IsBlocked(err):
		out.LogFailure(ctx, slog.LevelInfo, "edit message", err)
		return true
	case !tg.IsMessageGone(err):
		out.LogFailure(ctx, slog.LevelWarn, "edit message", err)
	}
	return false
}

// showDraft is show for the message of a draft, with a screen that is the same
// under a photo and without it. A nil kb leaves no buttons. It runs under the
// dialogue lock; left is as in showDraftAs.
func (h *handlers) showDraft(ctx context.Context, b *bot.Bot, d *draft, text string, kb *models.InlineKeyboardMarkup) (left int) {
	left, _ = h.showDraftAs(ctx, b, d, func(draft) (string, *models.InlineKeyboardMarkup) { return text, kb })
	return left
}

// showResult is showDraft without the dialogue lock: it deletes the photo left
// behind itself. It reports whether the screen was shown.
func (h *handlers) showResult(ctx context.Context, b *bot.Bot, d *draft, text string, kb *models.InlineKeyboardMarkup) bool {
	left, shown := h.showDraftAs(ctx, b, d, func(draft) (string, *models.InlineKeyboardMarkup) { return text, kb })
	h.dropMessage(ctx, b, d.chat, left)
	return shown
}

// showSticker is showDraft for a screen about the sticker. The picture of a
// mosaic must not stay above it, so the screen then goes into a new message.
func (h *handlers) showSticker(ctx context.Context, b *bot.Bot, d *draft, text string, kb *models.InlineKeyboardMarkup) (left int) {
	if d.photo == mosaicPhoto {
		d.leavePhoto()
	}
	return h.showDraft(ctx, b, d, text, kb)
}

// showDraftAs shows a draft's screen on its message, for a photo in the caption,
// and reports whether it did or the user blocked the bot. If the edit fails the
// draft moves to a new message, always a text, so the screen is built again for
// a draft without the photo.
//
// left is the photo the new message stands in for, 0 if there is none. The
// caller deletes it after the dialogue lock, which the user's next action may be
// waiting for. While nothing new is shown the photo stays, its buttons still
// lead on, and the draft remembers it.
func (h *handlers) showDraftAs(ctx context.Context, b *bot.Bot, d *draft, screen func(draft) (string, *models.InlineKeyboardMarkup)) (left int, shown bool) {
	ctx, cancel := replyCtx(ctx)
	defer cancel()
	text, kb := screen(*d)
	opts := []tg.MsgOpt{tg.WithKeyboard(kb)}
	if d.photo != noPhoto {
		opts = append(opts, tg.OnCaption())
	}
	if d.msg != 0 && h.edit(ctx, b, d.chat, d.msg, text, opts...) {
		return 0, true
	}
	moved := *d
	if d.photo != noPhoto {
		moved.leavePhoto()
		text, kb = screen(moved)
	}
	if moved.msg = h.out(b).Send(ctx, d.chat, text, tg.WithKeyboard(kb)); moved.msg == 0 {
		return 0, false
	}
	left, moved.left = moved.left, 0
	moved.lowest = true
	*d = moved
	return left, true
}

// editWaiting edits a message and, if Telegram answers 429, waits the
// retry_after it asks for and edits once more, when that fits ctx's deadline.
// Telegram rejected the first edit, so the second one cannot apply it twice.
// Most Files has a similar helper (retryOnRateLimit); a shared one in
// platform/tg is a separate change.
func editWaiting(ctx context.Context, out tg.Sender, chat int64, msg int, text string, opts ...tg.MsgOpt) error {
	err := out.TryEdit(ctx, chat, msg, text, opts...)
	var limited *bot.TooManyRequestsError
	if !errors.As(err, &limited) {
		return err
	}
	wait := time.Duration(limited.RetryAfter) * time.Second
	if deadline, ok := ctx.Deadline(); !ok || wait < 0 || wait >= time.Until(deadline) {
		return err
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return err
	case <-timer.C:
	}
	return out.TryEdit(ctx, chat, msg, text, opts...)
}
