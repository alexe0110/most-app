package telegram

import (
	"context"
	"fmt"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/tg"
)

// onWipeAsk asks to confirm deleting the user's data. Active Pro and the
// purchased mosaics left are named: they go too.
func (h *handlers) onWipeAsk(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, _ string) {
	h.out(b).Answer(ctx, q.ID)
	u, ok := userOf(ctx, &q.From)
	if !ok {
		return
	}
	chat, msg := where(q)
	st, err := h.Svc.Status(ctx, u)
	if err != nil {
		h.logFailure(ctx, "pro status", err)
		h.show(ctx, b, chat, msg, explain(err).text)
		return
	}
	text := textWipeAsk
	if !st.Until.IsZero() {
		text += fmt.Sprintf(textWipePro, st.Until.UTC().Format(dateLayout))
	}
	if st.PaidLeft > 0 {
		text += fmt.Sprintf(textWipePaid, st.PaidLeft)
	}
	h.show(ctx, b, chat, msg, text, tg.WithKeyboard(wipeKeyboard()))
}

// onWipeYes deletes the user's data in this bot and drops what the adapter
// holds in memory for them.
func (h *handlers) onWipeYes(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, _ string) {
	h.out(b).Answer(ctx, q.ID)
	u, ok := userOf(ctx, &q.From)
	if !ok {
		return
	}
	chat, msg := where(q)
	unlock, locked := h.st.lock(ctx, q.From.ID)
	if !locked {
		return
	}
	defer unlock()
	h.st.stopAlbums(q.From.ID) // DeleteData waits for the image being added
	if err := h.Svc.DeleteData(ctx, u); err != nil {
		h.logFailure(ctx, "delete user data", err)
		h.show(ctx, b, chat, msg, explain(err).text)
		return
	}
	h.groups.Drop(func(k albumKey) bool { return k.user == q.From.ID })
	h.st.forget(q.From.ID)
	h.Log.InfoContext(ctx, "user data deleted", "user_id", u.ID)
	h.show(ctx, b, chat, msg, textWiped)
}

func (h *handlers) onWipeNo(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, _ string) {
	h.out(b).Answer(ctx, q.ID)
	chat, msg := where(q)
	h.show(ctx, b, chat, msg, textWipeKept)
}
