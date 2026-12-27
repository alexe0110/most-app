package telegram

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

// The steps before compressing: the size, one of the buttons or typed, and for a PNG
// the format.

// A size of the user's own, in kilobytes: the bot takes no larger file, so a larger size
// would change nothing.
const (
	minCompressKB     = 1
	maxCompressKB     = tg.MaxFileBytes >> 10
	exampleCompressKB = 300
)

// onSize takes a size from a button. For a PNG the format comes next.
func (h *handlers) onSize(ctx context.Context, b *bot.Bot, cq *models.CallbackQuery, a action, token string) {
	d, res := h.dialogs.peek(cq.From.ID, token)
	if h.refuseTap(ctx, b, cq, res) {
		return
	}
	if d.asksFormat() {
		h.onStep(ctx, b, cq, token, next{step: stepFormat, limit: a.maxBytes})
		return
	}
	h.onAction(ctx, b, cq, a, token)
}

// onFormat compresses in the format of the button to the size chosen before.
func (h *handlers) onFormat(ctx context.Context, b *bot.Bot, cq *models.CallbackQuery, format convert.Format, token string) {
	d, res := h.dialogs.peek(cq.From.ID, token)
	if res == tapOK && d.step != stepFormat {
		res = tapMoved // no button of ours: there is no size yet
	}
	if h.refuseTap(ctx, b, cq, res) {
		return
	}
	h.onAction(ctx, b, cq, action{op: toolsbot.OpCompress, maxBytes: d.limit, format: format}, token)
}

// askFormat follows a typed size of a PNG. The question answered stays in the chat, so
// the next one is a message of its own.
func (h *handlers) askFormat(ctx context.Context, b *bot.Bot, user int64, d draft, limit int) {
	asked, res := h.dialogs.turn(user, d.token, next{step: stepFormat, limit: limit, msg: d.msg})
	if res != tapOK { // another message has answered or changed the draft
		h.send(ctx, b, d.chat, h.texts.unknown)
		return
	}
	h.present(ctx, b, user, asked, nil)
}

// customSize reads a size typed in kilobytes; wrong says what is expected of it.
func customSize(typed string) (a action, wrong string) {
	kb, err := strconv.Atoi(strings.TrimSpace(typed))
	if err != nil || kb < minCompressKB || kb > maxCompressKB {
		return action{}, fmt.Sprintf(textBadSize, kilobytes(minCompressKB), kilobytes(maxCompressKB))
	}
	return action{op: toolsbot.OpCompress, maxBytes: kb << 10, format: convert.JPEG}, ""
}
