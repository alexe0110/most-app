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
	out := h.out(b)
	d, ok := h.st.peek(tok, q.From.ID)
	if !ok || !d.image {
		h.staleButton(ctx, b, q)
		return
	}
	out.Answer(ctx, q.ID)
	u, ok := userOf(ctx, &q.From)
	if !ok {
		return
	}
	chat, msg := where(q)
	offer, err := h.Svc.OfferMosaic(ctx, u, d.fileID)
	if err != nil {
		h.logFailure(ctx, "offer mosaic", err)
		h.show(ctx, b, chat, msg, explain(err).text, tg.WithKeyboard(mosaicFailKeyboard(tok, err)))
		return
	}
	text := textMosaicAsk
	if offer.FreeLeft >= 0 {
		text += fmt.Sprintf(textMosaicLeft, offer.FreeLeft, stickerbot.FreeMosaics)
	}
	h.show(ctx, b, chat, msg, text, tg.WithKeyboard(gridKeyboard(tok, offer.Grids)))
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

// onBackToEmoji returns the prompt to the emoji choice.
func (h *handlers) onBackToEmoji(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, tok string) {
	if _, ok := h.st.peek(tok, q.From.ID); !ok {
		h.staleButton(ctx, b, q)
		return
	}
	h.out(b).Answer(ctx, q.ID)
	chat, msg := where(q)
	h.show(ctx, b, chat, msg, textAskEmoji, tg.WithKeyboard(emojiKeyboard(tok)))
}

// onGrid makes the mosaic of the size the user picked.
func (h *handlers) onGrid(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, rest string) {
	out := h.out(b)
	tok, g, ok := parseGridData(rest)
	if !ok {
		out.Answer(ctx, q.ID)
		return
	}
	d, ok := h.st.take(tok, q.From.ID)
	if !ok || !d.image {
		h.staleButton(ctx, b, q)
		return
	}
	out.Answer(ctx, q.ID)
	u, ok := userOf(ctx, &q.From)
	if !ok {
		return
	}
	d.chat, d.msg = where(q)
	d.msg = h.show(ctx, b, d.chat, d.msg, fmt.Sprintf(textMosaicWork, g.Tiles()))
	res, err := h.Svc.MakeMosaic(ctx, u, d.fileID, g)
	if err != nil {
		h.logFailure(ctx, "make mosaic", err)
		p := explain(err)
		if !p.retry && !errors.Is(err, stickerbot.ErrMosaicLimit) {
			h.show(ctx, b, d.chat, d.msg, p.text)
			return
		}
		h.st.putBack(tok, d)
		h.show(ctx, b, d.chat, d.msg, p.text, tg.WithKeyboard(mosaicFailKeyboard(tok, err)))
		return
	}
	h.show(ctx, b, d.chat, d.msg, fmt.Sprintf(textMosaicDone, g), tg.WithKeyboard(openKeyboard(res.Pack)))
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
