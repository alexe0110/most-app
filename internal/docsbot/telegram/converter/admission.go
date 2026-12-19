package converter

import (
	"context"
	"strconv"

	"github.com/go-telegram/bot"

	"github.com/alexe0110/most-app/internal/platform/admission"
)

// mediaUser uses the same identity as cloud backup when available.
func mediaUser(ctx context.Context, tgUser int64) string {
	user, ok := userID(ctx)
	key := string(user)
	if !ok {
		key = strconv.FormatInt(tgUser, 10)
	}
	return key
}

func (c *Converter) admit(ctx context.Context, b *bot.Bot, chatID, tgUser int64, cost int) (context.Context, func(), bool) {
	ctx, release, err := c.media.Acquire(ctx, mediaUser(ctx, tgUser), cost)
	if err != nil {
		c.out(b).Send(ctx, chatID, textMediaBusy)
		return ctx, nil, false
	}
	return ctx, release, true
}

// reserveMedia bounds per-user waiters without charging a process slot during
// dialogue-lock or Telegram progress-message waits.
func (c *Converter) reserveMedia(ctx context.Context, b *bot.Bot, chatID, tgUser int64, cost int) *admission.Reservation {
	r, err := c.media.Reserve(ctx, mediaUser(ctx, tgUser), cost)
	if err != nil {
		c.out(b).Send(ctx, chatID, textMediaBusy)
		return nil
	}
	return r
}
