package telegram

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// onMosaic shows the mosaic the picture would make, with a grid the service
// picks.
func (h *handlers) onMosaic(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, tok string) {
	h.previewMosaic(ctx, b, q, tok, stickerbot.Grid{})
}

// onGrid shows the mosaic with the grid of the button. It never makes one, so a
// button on an old message is safe.
func (h *handlers) onGrid(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, rest string) {
	tok, g, ok := parseGridData(rest)
	if !ok {
		h.out(b).Answer(ctx, q.ID)
		return
	}
	h.previewMosaic(ctx, b, q, tok, g)
}

// previewMosaic leads a button to the mosaic's preview, on the draft's message.
func (h *handlers) previewMosaic(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, tok string, g stickerbot.Grid) {
	unlock, locked := h.st.lock(ctx, q.From.ID)
	if !locked {
		return
	}
	d, ok := h.st.peek(tok, q.From.ID)
	if !ok || !d.image {
		h.staleButton(ctx, b, q, tok, true)
		unlock()
		return
	}
	if d.stage == stageMosaicRender { // the render under way will see the grid
		d.grid = g
		ok = h.st.setChoice(tok, d)
		unlock()
		if !ok {
			h.staleButton(ctx, b, q, tok, true)
			return
		}
		h.answerSoon(ctx, b, q)
		return
	}
	d.change()
	d.stage, d.grid = stageMosaicRender, g
	h.st.prompted(tok, d) // before the screen: a preview being made no longer counts
	left := h.showDraft(ctx, b, &d, textMosaicPreviewWork, nil)
	h.st.prompted(tok, d)
	unlock()
	h.answerSoon(ctx, b, q)
	h.dropMessage(ctx, b, d.chat, left)
	h.makeMosaicPreview(ctx, b, tok, d)
}

// makeMosaicPreview renders the mosaic of d's grid and shows it like makePreview
// does the sticker. The user may render one picture at a time, so a grid chosen
// meanwhile is drawn here next, in place of the one no longer wanted.
func (h *handlers) makeMosaicPreview(ctx context.Context, b *bot.Bot, tok string, d draft) {
	u, ok := userOf(ctx, &models.User{ID: d.owner})
	if !ok {
		return
	}
	for again := true; again; {
		again = false
		p, err := h.Svc.PreviewMosaic(ctx, u, stickerbot.MosaicChoice{
			FileID: d.fileID, Grid: d.grid, Width: d.width, Height: d.height,
		})
		if err != nil {
			h.logFailure(ctx, "preview mosaic", err)
		}
		left := h.showRender(ctx, b, tok, d, func(cur draft) int {
			if cur.grid != d.grid && (err != nil || cur.grid != p.Grid) {
				d, again = cur, true
				return 0
			}
			if err != nil {
				return h.mosaicPreviewFailed(ctx, b, tok, cur, err)
			}
			cur.stage, cur.grid, cur.grids = stageMosaic, p.Grid, p.Grids
			cur.width, cur.height = p.Width, p.Height
			return h.sendPreview(ctx, b, tok, cur, mosaicPreview(tok, p))
		})
		h.dropMessage(ctx, b, d.chat, left)
	}
}

// mosaicPreviewFailed explains why there is no preview. A photo already on the
// screen stays above the explanation. The sticker is still possible, whatever
// the reason.
func (h *handlers) mosaicPreviewFailed(ctx context.Context, b *bot.Bot, tok string, d draft, err error) (left int) {
	p := h.explainTo(d.owner, err)
	d.stage = stageEmoji
	left = h.showDraft(ctx, b, &d, p.text, mosaicFailKeyboard(tok, d, p.retry))
	h.st.prompted(tok, d)
	return left
}

// mosaicPreview shows a mosaic before it is made.
func mosaicPreview(tok string, p stickerbot.MosaicPreview) preview {
	return preview{png: p.PNG, photo: mosaicPhoto, screen: func(d draft, err error) (string, *models.InlineKeyboardMarkup) {
		text := mosaicCaption(p, d.photo == mosaicPhoto)
		switch {
		case tg.IsRefusal(err):
			text = textMosaicRefused + text
		case err != nil:
			text = textMosaicUnsure + text
		}
		return text, mosaicKeyboard(tok, d)
	}}
}

// mosaicCaption asks about the mosaic and tells what the user should know
// before it is made. The lines are named only under the photo that shows them.
func mosaicCaption(p stickerbot.MosaicPreview, photo bool) string {
	text := fmt.Sprintf(textMosaicPreview, p.Grid, p.Grid.Tiles())
	if photo {
		text += textMosaicLines
	}
	if p.CropLoss > 0 {
		text += fmt.Sprintf(textMosaicCrop, p.CropLoss)
	}
	if p.FreeLeft >= 0 {
		text += fmt.Sprintf(textMosaicLeft, p.FreeLeft, stickerbot.FreeMosaics)
	}
	return text + textMosaicPremium
}

// mosaicKeyboard is under the mosaic shown before it is made, or under the text
// that stands for a preview Telegram did not take. The other grids are at most
// three, so they share a row.
func mosaicKeyboard(tok string, d draft) *models.InlineKeyboardMarkup {
	var rows [][]models.InlineKeyboardButton
	if d.photo != mosaicPhoto {
		rows = append(rows, []models.InlineKeyboardButton{button(btnRetry, cbGrid+gridData(tok, d.grid))})
	}
	var others []models.InlineKeyboardButton
	for _, g := range d.grids {
		if g != d.grid {
			others = append(others, button(fmt.Sprintf("%s · %d", g, g.Tiles()), cbGrid+gridData(tok, g)))
		}
	}
	if len(others) > 0 {
		rows = append(rows, others)
	}
	return keyboard(append(rows,
		[]models.InlineKeyboardButton{button(btnMakeMosaic, cbMakeMosaic+revisionData(tok, d))},
		[]models.InlineKeyboardButton{button(btnBack, cbBackEmoji+tok)},
	)...)
}

// mosaicFailKeyboard leads on from a preview that failed: once more, if that may
// help, or back to the emoji, the sticker still possible.
func mosaicFailKeyboard(tok string, d draft, retry bool) *models.InlineKeyboardMarkup {
	back := []models.InlineKeyboardButton{button(btnBack, cbBackEmoji+tok)}
	if !retry {
		return keyboard(back)
	}
	again := cbGrid + gridData(tok, d.grid)
	if d.grid == (stickerbot.Grid{}) {
		again = cbMosaic + tok
	}
	return keyboard([]models.InlineKeyboardButton{button(btnRetry, again)}, back)
}

// mosaicLimitKeyboard is what a mosaic refused for the quota offers: Pro, or
// back to its preview, from where it can be made after the purchase too.
func mosaicLimitKeyboard(tok string, d draft) *models.InlineKeyboardMarkup {
	return keyboard(
		[]models.InlineKeyboardButton{button(fmt.Sprintf(btnBuy, stickerbot.ProPrice), cbBuy)},
		[]models.InlineKeyboardButton{button(btnBack, cbGrid+gridData(tok, d.grid))},
	)
}

func gridData(tok string, g stickerbot.Grid) string {
	return fmt.Sprintf("%s:%dx%d", tok, g.Cols, g.Rows)
}

// parseGridData reads what gridData writes.
func parseGridData(rest string) (string, stickerbot.Grid, bool) {
	tok, size, ok := strings.Cut(rest, ":")
	c, r, ok2 := strings.Cut(size, "x")
	cols, err1 := strconv.Atoi(c)
	rows, err2 := strconv.Atoi(r)
	g := stickerbot.Grid{Cols: cols, Rows: rows}
	if !ok || !ok2 || err1 != nil || err2 != nil || !g.Valid() {
		return "", stickerbot.Grid{}, false
	}
	return tok, g, true
}

// onBackToEmoji returns to the emoji choice, from a mosaic or from the sticker's
// preview.
func (h *handlers) onBackToEmoji(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, tok string) {
	unlock, locked := h.st.lock(ctx, q.From.ID)
	if !locked {
		return
	}
	d, ok := h.st.peek(tok, q.From.ID)
	if !ok || !d.image {
		h.staleButton(ctx, b, q, tok, true)
		unlock()
		return
	}
	msg := d.msg
	d.change()
	d.stage = stageEmoji
	h.st.prompted(tok, d) // before the screen: a preview being made no longer counts
	left := h.showSticker(ctx, b, &d, textAskEmoji, emojiKeyboard(tok))
	h.st.prompted(tok, d)
	if d.msg != msg {
		h.st.askedNow(d.owner, prompt{image: tok}) // the question is a new message now
	}
	unlock()
	h.out(b).Answer(ctx, q.ID)
	h.dropMessage(ctx, b, d.chat, left)
}
