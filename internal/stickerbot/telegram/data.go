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

// onWipeAsk asks to confirm deleting the user's data.
func (h *handlers) onWipeAsk(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, _ string) {
	h.out(b).Answer(ctx, q.ID)
	u, ok := userOf(ctx, &q.From)
	if !ok {
		return
	}
	h.askWipe(ctx, b, q, u, "")
}

// askWipe asks to confirm the deletion, after lead. Active Pro, the purchased
// mosaics left and those unsettled are named: they go too. The button carries what
// was named, so that nothing else is lost by pressing it later.
func (h *handlers) askWipe(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, u stickerbot.User, lead string) {
	chat, msg := where(q)
	st, err := h.Svc.Status(ctx, u)
	if err != nil {
		h.logFailure(ctx, "pro status", err)
		h.show(ctx, b, chat, msg, explain(err).text)
		return
	}
	text := lead + textWipeAsk
	if !st.Until.IsZero() {
		text += fmt.Sprintf(textWipePro, st.Until.UTC().Format(dateLayout))
	}
	if st.PaidLeft > 0 {
		text += fmt.Sprintf(textWipePaid, st.PaidLeft)
	}
	if st.Pending > 0 {
		text += fmt.Sprintf(textWipePending, st.Pending)
	}
	h.show(ctx, b, chat, msg, text, tg.WithKeyboard(wipeKeyboard(st.Losses())))
}

// wipeData is what the question named, after cbWipeYes: nothing if there was
// nothing to name, as on the buttons of older messages.
func wipeData(l stickerbot.Losses) string {
	if l == (stickerbot.Losses{}) {
		return ""
	}
	return fmt.Sprintf(":%d:%d:%d", l.ProUntil, l.PaidLeft, l.Pending)
}

// parseWipeData reads what wipeData writes.
func parseWipeData(rest string) (stickerbot.Losses, bool) {
	if rest == "" {
		return stickerbot.Losses{}, true
	}
	parts := strings.Split(rest, ":")
	if len(parts) != 4 || parts[0] != "" {
		return stickerbot.Losses{}, false
	}
	until, err1 := strconv.ParseInt(parts[1], 10, 64)
	paid, err2 := strconv.Atoi(parts[2])
	pending, err3 := strconv.Atoi(parts[3])
	return stickerbot.Losses{ProUntil: until, PaidLeft: paid, Pending: pending}, err1 == nil && err2 == nil && err3 == nil
}

// onWipeYes deletes the user's data in this bot and drops what the adapter
// holds in memory for them. If the question named something else than what would
// go, it is asked again; an album stopped by then offers to add the rest.
func (h *handlers) onWipeYes(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, rest string) {
	h.out(b).Answer(ctx, q.ID)
	u, ok := userOf(ctx, &q.From)
	if !ok {
		return
	}
	told, ok := parseWipeData(rest)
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
	err := h.Svc.DeleteData(ctx, u, told)
	if errors.Is(err, stickerbot.ErrLossesChanged) {
		h.askWipe(ctx, b, q, u, textWipeAgain)
		return
	}
	if err != nil {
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
