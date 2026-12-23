package telegram

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// onMakeMosaic makes the mosaic of the preview. Its button names the choice it
// was drawn for: one left from another grid makes nothing. The tap uses the
// draft up, so a second one makes nothing either.
func (h *handlers) onMakeMosaic(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, rest string) {
	tok, revision, ok := parseRevisionData(rest)
	u, isUser := userOf(ctx, &q.From)
	if !ok || !isUser {
		h.out(b).Answer(ctx, q.ID)
		return
	}
	unlock, locked := h.st.lock(ctx, q.From.ID)
	if !locked {
		return
	}
	d, ok := h.st.take(tok, q.From.ID, func(d draft) bool {
		return d.image && d.stage == stageMosaic && d.revision == revision
	})
	if !ok {
		h.staleButton(ctx, b, q, tok, true)
		unlock()
		return
	}
	h.out(b).Answer(ctx, q.ID)
	h.showDraft(ctx, b, &d, fmt.Sprintf(textMosaicWork, d.grid.Tiles()), nil)
	unlock()
	// The preview names free mosaics or nothing (Pro), never a purchased one.
	res, err := h.Svc.MakeMosaic(ctx, u, d.fileID, d.grid, stickerbot.UseFree)
	if err != nil {
		h.logFailure(ctx, "make mosaic", err)
		h.failDraft(ctx, b, tok, d, err)
		return
	}
	h.showMosaic(ctx, b, d, res)
}

// showMosaic gives the user the pack and then, if the bot can, the picture
// assembled in a message. Without that message the pack comes with how to put
// it together; the set is there either way, so nothing is made again.
func (h *handlers) showMosaic(ctx context.Context, b *bot.Bot, d draft, m stickerbot.Mosaic) {
	done := fmt.Sprintf(textMosaicDone, d.grid)
	byHand := done + fmt.Sprintf(textMosaicByHand, d.grid.Rows, d.grid.Cols)
	if !h.MosaicMessage || len(m.EmojiIDs) != d.grid.Tiles() {
		h.showDraft(ctx, b, &d, byHand, openKeyboard(m.Pack))
		return
	}
	h.showDraft(ctx, b, &d, done, openKeyboard(m.Pack))
	if !h.sendMosaic(ctx, b, d, m.EmojiIDs) {
		h.showDraft(ctx, b, &d, byHand, openKeyboard(m.Pack))
	}
}

// sendMosaic sends the assembled picture, once and within replyBudget, and
// reports whether it is in the chat. To a bot whose owner has no Telegram
// Premium, Telegram may refuse the message or keep it without the custom emoji;
// such a message is deleted.
func (h *handlers) sendMosaic(ctx context.Context, b *bot.Bot, d draft, ids []string) bool {
	ctx, cancel := replyCtx(ctx)
	defer cancel()
	out := h.out(b)
	text, entities := mosaicMessage(d.grid, ids)
	msg, err := out.TrySendMessage(ctx, d.chat, text, tg.WithEntities(entities))
	switch {
	case err != nil:
		out.LogFailure(ctx, logLevel(err), "send mosaic", err)
		return false
	case msg == nil:
		return false
	case hasEmoji(msg.Entities, ids):
		return true
	}
	h.Log.WarnContext(ctx, "telegram dropped the custom emoji of a mosaic")
	out.LogFailure(ctx, slog.LevelWarn, "delete mosaic without emoji", out.TryDelete(ctx, d.chat, msg.ID))
	return false
}

// hasEmoji reports whether the custom emoji among entities are exactly ids, in
// the order of the text.
func hasEmoji(entities []models.MessageEntity, ids []string) bool {
	kept := slices.DeleteFunc(slices.Clone(entities), func(e models.MessageEntity) bool {
		return e.Type != models.MessageEntityTypeCustomEmoji
	})
	slices.SortFunc(kept, func(a, b models.MessageEntity) int { return cmp.Compare(a.Offset, b.Offset) })
	return slices.EqualFunc(kept, ids, func(e models.MessageEntity, id string) bool { return e.CustomEmojiID == id })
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
