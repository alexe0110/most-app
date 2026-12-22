package telegram

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

const (
	// coverRowLen is how many numbers a row of the picker holds: Telegram
	// allows 8 buttons, and a grid has up to 10 on a side.
	coverRowLen = 5
	// maxCoverPage bounds the list page in the picker's buttons, which carry a
	// number too, so they fit 64 bytes. The list clamps a page past its end.
	maxCoverPage = 999_999
)

// onCover opens the cover screen of a pack. A sticker pack takes its cover from
// a sticker the user sends (onSticker), a mosaic from its own emoji.
func (h *handlers) onCover(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, rest string) {
	h.onPackButton(ctx, b, q, rest, packAction{"open cover", func(u stickerbot.User, btn packButton) (string, *models.InlineKeyboardMarkup, error) {
		p, err := h.Svc.Pack(ctx, u, btn.id)
		if err != nil {
			return "", nil, err
		}
		text, kb := coverScreen(p, btn)
		return text, kb, nil
	}})
}

// coverScreen is the first screen of the cover: how to set it, reset, back.
func coverScreen(p stickerbot.Pack, btn packButton) (string, *models.InlineKeyboardMarkup) {
	end := coverResetKeyboard(btn).InlineKeyboard
	switch {
	case p.Kind == stickerbot.KindStickers:
		return textCoverSticker, keyboard(end...)
	case p.Grid.Rows == 1: // nothing to pick a row from
		return fmt.Sprintf(textCoverCol, 1), keyboard(append(coverNumbers(cbCoverTile, btn, p.Grid.Cols, 0), end...)...)
	}
	prefix := cbCoverRow
	if p.Grid.Cols == 1 { // a row is a tile
		prefix = cbCoverTile
	}
	return fmt.Sprintf(textCoverRow, p.Grid), keyboard(append(coverNumbers(prefix, btn, p.Grid.Rows, 0), end...)...)
}

// onCoverRow asks for the column of the picked row; a row the grid does not
// have shows the first screen again.
func (h *handlers) onCoverRow(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, rest string) {
	btn, row, ok := parseCoverButton(rest)
	if !ok {
		h.out(b).Answer(ctx, q.ID, tg.WithToast(textActionGone))
		return
	}
	pack := string(btn.id) + btn.from.data()
	h.onPackButton(ctx, b, q, pack, packAction{"pick cover row", func(u stickerbot.User, btn packButton) (string, *models.InlineKeyboardMarkup, error) {
		p, err := h.Svc.Pack(ctx, u, btn.id)
		if err != nil {
			return "", nil, err
		}
		if row > p.Grid.Rows {
			text, kb := coverScreen(p, btn)
			return text, kb, nil
		}
		rows := coverNumbers(cbCoverTile, btn, p.Grid.Cols, (row-1)*p.Grid.Cols)
		back := []models.InlineKeyboardButton{button(btnBack, cbCover+pack)}
		return fmt.Sprintf(textCoverCol, row), keyboard(append(rows, back)...), nil
	}})
}

func (h *handlers) onCoverTile(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, rest string) {
	btn, tile, ok := parseCoverButton(rest)
	if !ok {
		h.out(b).Answer(ctx, q.ID, tg.WithToast(textActionGone))
		return
	}
	h.changeCover(ctx, b, q, coverChange{btn, "set mosaic cover", textCoverDone, func(u stickerbot.User) (stickerbot.Pack, error) {
		return h.Svc.SetMosaicCover(ctx, u, btn.id, tile)
	}})
}

func (h *handlers) onCoverReset(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, rest string) {
	btn, ok := parsePackButton(rest)
	if !ok {
		h.out(b).Answer(ctx, q.ID, tg.WithToast(textActionGone))
		return
	}
	h.changeCover(ctx, b, q, coverChange{btn, "reset cover", textCoverReset, func(u stickerbot.User) (stickerbot.Pack, error) {
		return h.Svc.ResetCover(ctx, u, btn.id)
	}})
}

// coverChange is what a button of the cover screens does.
type coverChange struct {
	btn  packButton
	what string // for the log
	done string // format of the result, with the pack's title
	run  func(stickerbot.User) (stickerbot.Pack, error)
}

// changeCover changes a cover and shows the pack's card with the result. A
// failure that may be repeated offers the same button again.
func (h *handlers) changeCover(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, c coverChange) {
	h.out(b).Answer(ctx, q.ID)
	u, ok := userOf(ctx, &q.From)
	if !ok {
		return
	}
	p, err := c.run(u)
	var text string
	var kb *models.InlineKeyboardMarkup
	if err != nil {
		h.logFailure(ctx, c.what, err)
		text, kb = h.explainTo(q.From.ID, err).text, coverFailKeyboard(c.btn, q.Data, err)
	} else {
		text = fmt.Sprintf(c.done, h.Svc.ShortTitle(p.Title)) + "\n\n" + h.packCard(p)
		kb = packKeyboard(p, c.btn.from)
	}
	chat, msg := where(q)
	h.show(ctx, b, chat, msg, text, tg.WithKeyboard(kb))
}

// onCoverSticker makes the sticker the user sent the cover of its pack. The
// draft is the one of the delete button: whichever is pressed first uses it.
func (h *handlers) onCoverSticker(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, tok string) {
	unlock, locked := h.st.lock(ctx, q.From.ID)
	if !locked {
		return
	}
	d, ok := h.st.take(tok, q.From.ID, func(d draft) bool { return d.cover })
	if !ok {
		h.staleButton(ctx, b, q, tok, false)
		unlock()
		return
	}
	unlock()
	h.out(b).Answer(ctx, q.ID)
	u, ok := userOf(ctx, &q.From)
	if !ok {
		return
	}
	d.chat, d.msg = where(q)
	d.msg = h.show(ctx, b, d.chat, d.msg, textCoverWorking)
	p, err := h.Svc.SetStickerCover(ctx, u, d.setName, d.uniqueID)
	if err != nil {
		h.logFailure(ctx, "set sticker cover", err)
		h.failDraft(ctx, b, tok, d, err)
		return
	}
	h.show(ctx, b, d.chat, d.msg, fmt.Sprintf(textCoverDone, h.Svc.ShortTitle(p.Title)), tg.WithKeyboard(openKeyboard(p)))
}

// coverResetKeyboard resets the cover or leads back to the pack.
func coverResetKeyboard(btn packButton) *models.InlineKeyboardMarkup {
	reset := []models.InlineKeyboardButton{button(btnCoverReset, cbCoverReset+string(btn.id)+btn.from.data())}
	return keyboard(append([][]models.InlineKeyboardButton{reset}, toPackKeyboard(btn).InlineKeyboard...)...)
}

// coverFailKeyboard leads on from a failed change; again is the data of the
// button that failed.
func coverFailKeyboard(btn packButton, again string, err error) *models.InlineKeyboardMarkup {
	switch {
	case errors.Is(err, stickerbot.ErrSetChanged):
		return coverResetKeyboard(btn)
	case explain(err).retry:
		retry := []models.InlineKeyboardButton{button(btnRetry, again)}
		return keyboard(append([][]models.InlineKeyboardButton{retry}, toPackKeyboard(btn).InlineKeyboard...)...)
	}
	return packFailKeyboard(btn, err)
}

// coverNumbers are buttons 1 to n; the data of button i carries before+i.
func coverNumbers(prefix string, btn packButton, n, before int) [][]models.InlineKeyboardButton {
	btn.from.number = min(btn.from.number, maxCoverPage)
	data := prefix + string(btn.id) + btn.from.data() + ":"
	var rows [][]models.InlineKeyboardButton
	for i := 1; i <= n; i++ {
		if i%coverRowLen == 1 {
			rows = append(rows, nil)
		}
		last := len(rows) - 1
		rows[last] = append(rows[last], button(strconv.Itoa(i), data+strconv.Itoa(before+i)))
	}
	return rows
}

// parseCoverButton reads "<pack id><list page>:<number from 1>".
func parseCoverButton(rest string) (packButton, int, bool) {
	i := strings.LastIndexByte(rest, ':')
	if i < 0 {
		return packButton{}, 0, false
	}
	n, err := strconv.Atoi(rest[i+1:])
	btn, ok := parsePackButton(rest[:i])
	return btn, n, ok && err == nil && n > 0 && strconv.Itoa(n) == rest[i+1:]
}
