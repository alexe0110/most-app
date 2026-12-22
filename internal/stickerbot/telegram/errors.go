package telegram

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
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

// explain picks the user's text for an error of the domain. An error it does
// not know is a failure of the bot or Telegram: the user may try again.
func explain(err error) problem {
	var rl *stickerbot.RateLimitedError
	switch {
	// The unconfirmed errors go first: they also wrap the call's own failure.
	// Repeating could make the sticker or the set twice, so no retry buttons.
	case errors.Is(err, stickerbot.ErrUnconfirmed):
		return problem{textUnconfirmed, false}
	case errors.Is(err, stickerbot.ErrSetUnconfirmed):
		return problem{textSetUnconfirmed, false}
	// A cover may be set again and again, so its buttons stay.
	case errors.Is(err, stickerbot.ErrCoverUnconfirmed):
		return problem{textCoverUnconfirmed, true}
	case errors.Is(err, stickerbot.ErrCoverRejected):
		return problem{textCoverRejected, true}
	case errors.Is(err, stickerbot.ErrCoverKind):
		return problem{textCoverKind, false}
	case errors.Is(err, stickerbot.ErrSetChanged):
		return problem{textSetChanged, false}
	case errors.Is(err, stickerbot.ErrTitleRejected):
		return problem{textTitleRejected, false}
	case errors.Is(err, stickerbot.ErrSameTitle):
		return problem{textSameTitle, false}
	case errors.As(err, &rl):
		return problem{fmt.Sprintf(textRateLimited, max(1, int(math.Ceil(rl.RetryAfter.Seconds())))), true}
	case admission.Rejected(err):
		return problem{textMediaBusy, true}
	case errors.Is(err, stickerbot.ErrFileTooLarge):
		return problem{textFileTooLarge, false}
	case errors.Is(err, stickerbot.ErrUnsupportedImage):
		return problem{textBadImage, false}
	case errors.Is(err, stickerbot.ErrImageTooLarge):
		return problem{textHugeImage, false}
	case errors.Is(err, stickerbot.ErrBadEmoji):
		return problem{textBadEmojiTg, true}
	case errors.Is(err, stickerbot.ErrBadGrid):
		return problem{textMosaicTooThin, false}
	case errors.Is(err, stickerbot.ErrMosaicLimit):
		return problem{fmt.Sprintf(textMosaicLimit, stickerbot.FreeMosaics), false}
	case errors.Is(err, stickerbot.ErrStickerCopies):
		return problem{textCopies, false}
	case errors.Is(err, stickerbot.ErrStickerGone):
		return problem{textStickerGone, false}
	case errors.Is(err, stickerbot.ErrNotFound), errors.Is(err, stickerbot.ErrSetGone):
		return problem{textPackGone, false}
	}
	return problem{textFailed, true}
}

// known reports an error that explain names: it is the user's input or a
// Telegram limit, not a failure worth an error log.
func known(err error) bool { return explain(err).text != textFailed }

// logFailure logs a failed use case once: an unknown error, a set left
// without a pack or a set whose outcome is unknown (they need a person,
// whatever the cause) at Error, an unconfirmed sticker add, a refused title and
// a cover that was refused or left unconfirmed at Warn, the rest at Info.
// Content and file ids are never logged.
func (h *handlers) logFailure(ctx context.Context, what string, err error) {
	level := slog.LevelInfo
	switch {
	case errors.Is(err, stickerbot.ErrOrphanSet), errors.Is(err, stickerbot.ErrSetUnconfirmed),
		!known(err) && !errors.Is(err, context.Canceled):
		level = slog.LevelError
	case errors.Is(err, stickerbot.ErrUnconfirmed), errors.Is(err, stickerbot.ErrCoverUnconfirmed),
		errors.Is(err, stickerbot.ErrCoverRejected), errors.Is(err, stickerbot.ErrTitleRejected):
		level = slog.LevelWarn
	}
	h.Log.Log(ctx, level, what, "err", err)
}

// replyBudget bounds how long a reply may take once a use case is done,
// waiting out a 429 included.
const replyBudget = 10 * time.Second

// show puts text on the message msg of chat, or sends it as a new message when
// there is none or the edit fails, and returns the id of the message that
// shows it (msg if nothing does). It runs detached from the update within
// replyBudget: the outcome of a use case is shown even if the update expired
// meanwhile. A 429 on the edit is waited out once if it fits the budget. A
// user who blocked the bot gets nothing. The use case is never repeated.
func (h *handlers) show(ctx context.Context, b *bot.Bot, chat int64, msg int, text string, opts ...tg.MsgOpt) int {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), replyBudget)
	defer cancel()
	out := h.out(b)
	if msg != 0 {
		err := editWaiting(ctx, out, chat, msg, text, opts...)
		switch {
		case err == nil:
			return msg
		case tg.IsBlocked(err):
			out.LogFailure(ctx, slog.LevelInfo, "edit message", err)
			return msg
		case !tg.IsMessageGone(err):
			out.LogFailure(ctx, slog.LevelWarn, "edit message", err)
		}
	}
	if id := out.Send(ctx, chat, text, opts...); id != 0 {
		return id
	}
	return msg
}

// showDraft is show for the message of a draft: it edits the caption if that
// is the preview's photo. A new message is always a text, and the draft moves
// to it. A nil kb leaves no buttons.
func (h *handlers) showDraft(ctx context.Context, b *bot.Bot, d *draft, text string, kb *models.InlineKeyboardMarkup) {
	opts := []tg.MsgOpt{tg.WithKeyboard(kb)}
	if d.photo {
		opts = append(opts, tg.OnCaption())
	}
	msg := h.show(ctx, b, d.chat, d.msg, text, opts...)
	d.photo = d.photo && msg == d.msg
	d.msg = msg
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
