package telegram

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"

	"github.com/go-telegram/bot"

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

// logFailure logs a failed use case once: an unknown error or a set left
// without a pack (it needs a person, whatever the cause) at Error, the rest
// at Info. Content and file ids are never logged.
func (h *handlers) logFailure(ctx context.Context, what string, err error) {
	level := slog.LevelInfo
	if errors.Is(err, stickerbot.ErrOrphanSet) || (!known(err) && !errors.Is(err, context.Canceled)) {
		level = slog.LevelError
	}
	h.Log.Log(ctx, level, what, "err", err)
}

// show puts text on the message msg of chat, or sends it as a new message when
// there is none or it can no longer be edited.
func (h *handlers) show(ctx context.Context, b *bot.Bot, chat int64, msg int, text string, opts ...tg.MsgOpt) {
	out := h.out(b)
	if msg != 0 {
		err := out.TryEdit(ctx, chat, msg, text, opts...)
		if err == nil || !tg.IsMessageGone(err) {
			if err != nil {
				out.LogFailure(ctx, slog.LevelWarn, "edit message", err)
			}
			return
		}
	}
	out.Send(ctx, chat, text, opts...)
}
