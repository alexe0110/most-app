package telegram

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// onMosaic offers mosaic sizes for the picture, or the Pro offer when the free
// mosaics are used up. The draft stays: the user may still go back to emoji.
func (h *handlers) onMosaic(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, tok string) {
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
	h.st.prompted(tok, d)
	unlock()
	h.out(b).Answer(ctx, q.ID)
	u, ok := userOf(ctx, &q.From)
	if !ok {
		return
	}
	offer, err := h.Svc.OfferMosaic(ctx, u, d.fileID)
	if err != nil {
		h.logFailure(ctx, "offer mosaic", err)
	}
	unlock, locked = h.st.lock(ctx, q.From.ID)
	if !locked {
		return
	}
	defer unlock()
	current, ok := h.st.peek(tok, q.From.ID)
	if !ok || current.revision != d.revision {
		return
	}
	if err != nil {
		h.showDraft(ctx, b, &d, h.explainTo(d.owner, err).text, mosaicFailKeyboard(tok, err))
	} else {
		text := textMosaicAsk
		if offer.FreeLeft >= 0 {
			text += fmt.Sprintf(textMosaicLeft, offer.FreeLeft, stickerbot.FreeMosaics)
		}
		h.showDraft(ctx, b, &d, text, gridKeyboard(tok, offer.Grids))
	}
	h.st.prompted(tok, d)
}

// mosaicFailKeyboard leads on from a failed mosaic: to Pro when the free
// mosaics are used up, else back to the emoji, the sticker still possible.
func mosaicFailKeyboard(tok string, err error) *models.InlineKeyboardMarkup {
	back := []models.InlineKeyboardButton{button(btnBack, cbBackEmoji+tok)}
	if errors.Is(err, stickerbot.ErrMosaicLimit) {
		buy := []models.InlineKeyboardButton{button(fmt.Sprintf(btnBuy, stickerbot.ProPrice), cbBuy)}
		return keyboard(buy, back)
	}
	return keyboard(back)
}

// onBackToEmoji returns to the emoji choice, from the sizes of a mosaic or from
// the preview.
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
	h.showDraft(ctx, b, &d, textAskEmoji, emojiKeyboard(tok))
	h.st.prompted(tok, d)
	unlock()
	h.out(b).Answer(ctx, q.ID)
}

// onGrid makes the mosaic of the size the user picked.
func (h *handlers) onGrid(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, rest string) {
	out := h.out(b)
	tok, g, ok := parseGridData(rest)
	if !ok {
		out.Answer(ctx, q.ID)
		return
	}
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
	out.Answer(ctx, q.ID)
	u, ok := userOf(ctx, &q.From)
	if !ok {
		unlock()
		return
	}
	h.showDraft(ctx, b, &d, fmt.Sprintf(textMosaicWork, g.Tiles()), nil)
	unlock()
	res, err := h.Svc.MakeMosaic(ctx, u, d.fileID, g)
	if err != nil {
		h.logFailure(ctx, "make mosaic", err)
		p := h.explainTo(d.owner, err)
		waitCtx, cancel := replyCtx(ctx)
		defer cancel()
		unlock, locked := h.st.lock(waitCtx, d.owner)
		if !locked {
			h.showDraft(ctx, b, &d, p.text, nil)
			return
		}
		defer unlock()
		if (!p.retry && !errors.Is(err, stickerbot.ErrMosaicLimit)) || !h.st.latest(tok, d.owner) {
			h.showDraft(ctx, b, &d, p.text, nil)
			return
		}
		h.showDraft(ctx, b, &d, p.text, mosaicFailKeyboard(tok, err))
		h.st.putBack(tok, d)
		return
	}
	h.showDraft(ctx, b, &d, fmt.Sprintf(textMosaicDone, g), openKeyboard(res.Pack))
	if h.MosaicMessage && len(res.EmojiIDs) == g.Tiles() {
		text, entities := mosaicMessage(g, res.EmojiIDs)
		if _, err := out.TrySend(ctx, d.chat, text, tg.WithEntities(entities)); err != nil {
			out.LogFailure(ctx, logLevel(err), "send mosaic", err)
		}
	}
}

// mosaicMessage lays the tiles out as rows of custom emoji. Each tile is the
// mosaic emoji with a custom_emoji entity over it; offsets count UTF-16 units.
func mosaicMessage(g stickerbot.Grid, ids []string) (string, []models.MessageEntity) {
	placeholder := stickerbot.MosaicEmoji
	width := utf16Len(placeholder)
	var sb strings.Builder
	entities := make([]models.MessageEntity, 0, len(ids))
	offset := 0
	for i, id := range ids {
		if i > 0 && i%g.Cols == 0 {
			sb.WriteByte('\n')
			offset++
		}
		sb.WriteString(placeholder)
		entities = append(entities, models.MessageEntity{
			Type: models.MessageEntityTypeCustomEmoji, Offset: offset, Length: width, CustomEmojiID: id,
		})
		offset += width
	}
	return sb.String(), entities
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}
