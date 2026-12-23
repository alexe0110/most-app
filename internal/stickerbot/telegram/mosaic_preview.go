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

// gridBelow ends the data of a grid button on a message below the mosaic's, the
// one that thanks for a purchase: the preview then comes in a new message there.
const gridBelow = ":n"

// onGrid shows the mosaic with the grid of the button. It never makes one, so a
// button on an old message is safe.
func (h *handlers) onGrid(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, rest string) {
	tok, g, ok := parseGridData(strings.TrimSuffix(rest, gridBelow))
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
	if strings.HasSuffix(q.Data, gridBelow) && d.msg != 0 {
		d.leavePhoto()
	}
	d.stage, d.grid = stageMosaicRender, g
	h.st.prompted(tok, d) // before the screen: a preview being made no longer counts
	left := h.showDraft(ctx, b, &d, textMosaicPreviewWork, nil)
	h.st.prompted(tok, d)
	unlock()
	h.answerSoon(ctx, b, q)
	h.dropMessage(ctx, b, d.chat, left)
	h.makeMosaicPreview(ctx, b, tok, d, false)
}

// previewMosaicAgain shows the preview once more, with its new terms, in place of
// a mosaic refused by them: a taken draft goes back to where it was asked about.
// It reports false if the picture is no longer the user's newest.
func (h *handlers) previewMosaicAgain(ctx context.Context, b *bot.Bot, tok string, d draft) bool {
	waitCtx, cancel := replyCtx(ctx)
	defer cancel()
	unlock, locked := h.st.lock(waitCtx, d.owner)
	if !locked {
		return false
	}
	owner, used := h.st.used.Get(tok)
	if !used || owner != d.owner || !h.st.latest(tok, d.owner) {
		unlock()
		return false
	}
	d.stage = stageMosaicRender
	h.st.putBack(tok, d)
	left := h.showDraft(ctx, b, &d, textMosaicPreviewWork, nil)
	h.st.prompted(tok, d)
	unlock()
	h.dropMessage(ctx, b, d.chat, left)
	h.makeMosaicPreview(ctx, b, tok, d, true)
	return true
}

// makeMosaicPreview renders the mosaic of d's grid and shows it like makePreview
// does the sticker. The user may render one picture at a time, so a grid chosen
// meanwhile is drawn here next, in place of the one no longer wanted. changed
// says that the user agreed to other terms.
func (h *handlers) makeMosaicPreview(ctx context.Context, b *bot.Bot, tok string, d draft, changed bool) {
	u, ok := userOf(ctx, &models.User{ID: d.owner})
	if !ok {
		return
	}
	var events []stickerbot.EventName
	for again := true; again; {
		again = false
		p, err := h.Svc.PreviewMosaic(ctx, u, stickerbot.MosaicChoice{
			FileID: d.fileID, Grid: d.grid, Width: d.width, Height: d.height,
		})
		if err != nil {
			h.logFailure(ctx, "preview mosaic", err)
		}
		screen := mosaicScreen{MosaicPreview: p, changed: changed}
		if err == nil && p.Takes == "" {
			if screen.note = h.purchaseNote(ctx, d.owner); screen.note == "" {
				screen.offers = append(h.Svc.MosaicOffers(), stickerbot.ProOffer())
			}
		}
		left := h.showRender(ctx, b, tok, d, func(cur draft) int {
			if cur.grid != d.grid && (err != nil || cur.grid != p.Grid) {
				d, again = cur, true
				return 0
			}
			if err != nil {
				return h.mosaicPreviewFailed(ctx, b, tok, cur, err)
			}
			events = mosaicEvents(cur, screen)
			cur.stage, cur.grid, cur.grids = stageMosaic, p.Grid, p.Grids
			cur.width, cur.height, cur.takes = p.Width, p.Height, p.Takes
			cur.limitHit = cur.limitHit || len(screen.offers) > 0
			return h.sendPreview(ctx, b, tok, cur, mosaicPreview(tok, screen))
		})
		h.dropMessage(ctx, b, d.chat, left)
	}
	for _, name := range events {
		h.Svc.Track(ctx, stickerbot.Event{User: u.ID, Name: name})
	}
}

// mosaicEvents are what the preview s adds to the story of the picture d: the
// first one offers a mosaic, the first with nothing left to make it with offers a
// purchase, if one is on sale. Neither is repeated, not even if the user bought
// mosaics and got their Stars back in between.
func mosaicEvents(d draft, s mosaicScreen) []stickerbot.EventName {
	var events []stickerbot.EventName
	if len(d.grids) == 0 {
		events = append(events, stickerbot.EventMosaicOffered)
	}
	if len(s.offers) > 0 && !d.limitHit {
		events = append(events, stickerbot.EventFreeLimitHit)
	}
	return events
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

// mosaicScreen is a mosaic to show and what goes with it.
type mosaicScreen struct {
	stickerbot.MosaicPreview
	offers  []stickerbot.Offer // what is on sale, Pro last, when nothing is left to make it with
	note    string             // why nothing is on sale then
	changed bool               // the user agreed to other terms, and the mosaic is not made
}

// mosaicPreview shows a mosaic before it is made.
func mosaicPreview(tok string, s mosaicScreen) preview {
	return preview{png: s.PNG, photo: mosaicPhoto, screen: func(d draft, err error) (string, *models.InlineKeyboardMarkup) {
		text := mosaicCaption(s, d.photo == mosaicPhoto)
		instead := textMosaicBlind
		if s.Takes == "" {
			instead = textMosaicAgain
		}
		switch {
		case tg.IsRefusal(err):
			text = textMosaicRefused + instead + text
		case err != nil:
			text = textMosaicUnsure + instead + text
		case s.changed:
			text = textMosaicChanged + text
		}
		return text, mosaicKeyboard(tok, d, s.offers)
	}}
}

// mosaicCaption asks about the mosaic and tells what the user should know
// before it is made, what it takes above all. The lines and the white in place of
// transparency are named only under the photo that shows them.
func mosaicCaption(p mosaicScreen, photo bool) string {
	ask := textMosaicPreview
	if p.Takes == "" {
		ask = textMosaicShown
	}
	text := fmt.Sprintf(ask, p.Grid, p.Grid.Tiles())
	if photo {
		text += textMosaicLines
		if p.Transparent {
			text += textMosaicWhite
		}
	}
	if p.CropLoss > 0 {
		text += fmt.Sprintf(textMosaicCrop, p.CropLoss)
	}
	window := days(stickerbot.FreeWindow)
	switch p.Takes {
	case stickerbot.UsePro:
		text += textMosaicPro
	case stickerbot.UseFree:
		text += fmt.Sprintf(textMosaicFree, p.FreeLeft, stickerbot.FreeMosaics, window)
	case stickerbot.UsePaid:
		text += fmt.Sprintf(textMosaicPaid, p.PaidLeft)
	default:
		text += fmt.Sprintf(textMosaicNone, stickerbot.FreeMosaics, window) + p.wayOn()
	}
	return text + textMosaicPremium
}

// wayOn is what a user with nothing left to make the mosaic with can do.
func (p mosaicScreen) wayOn() string {
	switch len(p.offers) {
	case 0:
		return "\n\n" + p.note
	case 1:
		return textMosaicNonePro
	}
	return textMosaicNoneBuy
}

// mosaicKeyboard is under the mosaic shown before it is made, or under the text
// that stands for a preview Telegram did not take. The other grids are at most
// three, so they share a row. The button that makes the mosaic says if it takes a
// purchased one; with nothing left, the offers stand in its place.
func mosaicKeyboard(tok string, d draft, offers []stickerbot.Offer) *models.InlineKeyboardMarkup {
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
	switch d.takes {
	case "":
		rows = append(rows, offerRows(offers, stickerbot.EntryLimit)...)
	case stickerbot.UsePaid:
		rows = append(rows, []models.InlineKeyboardButton{button(btnMakePaid, cbMakeMosaic+revisionData(tok, d))})
	default:
		rows = append(rows, []models.InlineKeyboardButton{button(btnMakeMosaic, cbMakeMosaic+revisionData(tok, d))})
	}
	return keyboard(append(rows, []models.InlineKeyboardButton{button(btnBack, cbBackEmoji+tok)})...)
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
	d.change()
	d.stage = stageEmoji
	h.st.prompted(tok, d) // before the screen: a preview being made no longer counts
	left := h.showSticker(ctx, b, &d, textAskEmoji, emojiKeyboard(tok))
	h.st.prompted(tok, d)
	unlock()
	h.out(b).Answer(ctx, q.ID)
	h.dropMessage(ctx, b, d.chat, left)
}
