package telegram

import (
	"context"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

// onFeedbackReply sends the team's reply to its author. A reply that answers no
// request is an ordinary message of the owner when the support chat is their
// private chat: it is handled as usual.
func (h *handlers) onFeedbackReply(ctx context.Context, b *bot.Bot, u *models.Update) {
	if h.feedback.Reply(ctx, b, u) {
		h.route(ctx, b, u)
	}
}

// route handles a message the way the handlers registered after the support
// ones would (Register): keep the two in sync.
func (h *handlers) route(ctx context.Context, b *bot.Bot, u *models.Update) {
	switch {
	case ownsSticker(u):
		h.onSticker(ctx, b, u)
	case ownsAlbum(u):
		h.onAlbumPart(ctx, b, u)
	case ownsOtherMedia(u):
		h.onOtherMedia(ctx, b, u)
	case ownsImage(u):
		h.onImage(ctx, b, u)
	case ownsText(u):
		h.onText(ctx, b, u)
	}
}
