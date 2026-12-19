// Package telegram is the Telegram adapter of Most Stickers: the inbound
// handlers that turn updates into stickerbot.Service calls, and the outbound
// adapters (Files, Sets, Payments) over the Bot API.
package telegram

import (
	"context"
	"log/slog"
	"strings"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// Deps are the collaborators of the inbound adapter.
type Deps struct {
	Log *slog.Logger
	Svc *stickerbot.Service
	// Support is who users write to about payments (/paysupport), e.g. "@name".
	Support string
	// AdminTgID may use /refund; zero turns the command off.
	AdminTgID int64
	// MosaicMessage sends a finished mosaic as a message of custom emoji. Bots
	// may use custom emoji only when the bot's owner has Telegram Premium.
	MosaicMessage bool
}

// handlers holds the adapter's state: drafts waiting for the user's choice and
// users who are typing a pack title. All of it is memory only (see stores.go).
type handlers struct {
	Deps
	st *stores
}

// Register wires the handlers onto b. Order matters, the first match wins:
// commands, payment updates, buttons, then messages by what they carry, and
// plain text last.
func Register(b *bot.Bot, deps Deps) {
	h := &handlers{Deps: deps, st: newStores()}
	for cmd, fn := range map[string]bot.HandlerFunc{
		"start": h.start, "help": h.help, "packs": h.packs, "newpack": h.newPack,
		"pro": h.pro, "paysupport": h.support, "terms": h.terms, "refund": h.refund,
	} {
		b.RegisterHandler(bot.HandlerTypeMessageText, cmd, bot.MatchTypeCommandStartOnly, fn)
	}
	b.RegisterHandlerMatchFunc(ownsPayment, h.onPayment)
	b.RegisterHandlerMatchFunc(ownsRefund, h.onRefunded)
	b.RegisterHandlerMatchFunc(ownsPreCheckout, h.onPreCheckout)
	b.RegisterHandlerMatchFunc(ownsCallback, h.callback)
	b.RegisterHandlerMatchFunc(ownsSticker, h.onSticker)
	b.RegisterHandlerMatchFunc(ownsOtherMedia, h.onOtherMedia) // before images: an animation also carries a document
	b.RegisterHandlerMatchFunc(ownsImage, h.onImage)
	b.RegisterHandlerMatchFunc(ownsText, h.onText)
}

// GroupNotice is the text sent to a group before the bot leaves it.
func GroupNotice() string { return textGroupNotice }

// Commands is the command menu, published at startup via setMyCommands.
// /refund is for the admin and stays out of it.
func Commands() []models.BotCommand {
	return []models.BotCommand{
		{Command: "start", Description: cmdDescStart},
		{Command: "packs", Description: cmdDescPacks},
		{Command: "newpack", Description: cmdDescNewPack},
		{Command: "pro", Description: cmdDescPro},
		{Command: "help", Description: cmdDescHelp},
		{Command: "paysupport", Description: cmdDescSupport},
		{Command: "terms", Description: cmdDescTerms},
	}
}

func ownsPayment(u *models.Update) bool {
	return u.Message != nil && u.Message.SuccessfulPayment != nil
}

func ownsRefund(u *models.Update) bool {
	return u.Message != nil && u.Message.RefundedPayment != nil
}

func ownsPreCheckout(u *models.Update) bool { return u.PreCheckoutQuery != nil }

func ownsCallback(u *models.Update) bool {
	return u.CallbackQuery != nil && strings.HasPrefix(u.CallbackQuery.Data, cbPrefix)
}

func ownsSticker(u *models.Update) bool { return u.Message != nil && u.Message.Sticker != nil }

// ownsImage matches a photo or a document; the handler tells a document that is
// not an image apart, so it never reaches the text handler.
func ownsImage(u *models.Update) bool {
	return u.Message != nil && (len(u.Message.Photo) > 0 || u.Message.Document != nil)
}

func ownsOtherMedia(u *models.Update) bool {
	m := u.Message
	return m != nil && (m.Animation != nil || m.Video != nil || m.VideoNote != nil ||
		m.Voice != nil || m.Audio != nil || m.Contact != nil || m.Location != nil || m.Poll != nil)
}

func ownsText(u *models.Update) bool { return u.Message != nil && u.Message.Text != "" }

// userOf is who the update acts for: the internal id that the ensureUser
// middleware put in ctx and the Telegram id.
func userOf(ctx context.Context, from *models.User) (stickerbot.User, bool) {
	id, ok := tg.UserIDFromContext(ctx)
	if !ok || from == nil {
		return stickerbot.User{}, false
	}
	return stickerbot.User{ID: stickerbot.UserID(id), TgID: from.ID}, true
}

func (h *handlers) out(b *bot.Bot) tg.Sender { return tg.NewSender(b, h.Log) }

// start greets the user; /start pro, from a forwarded invoice, opens /pro.
func (h *handlers) start(ctx context.Context, b *bot.Bot, u *models.Update) {
	h.st.titles.Delete(u.Message.Chat.ID)
	if _, arg, _ := strings.Cut(u.Message.Text, " "); strings.TrimSpace(arg) == startPro {
		h.pro(ctx, b, u)
		return
	}
	h.out(b).Send(ctx, u.Message.Chat.ID, textStart)
}

func (h *handlers) help(ctx context.Context, b *bot.Bot, u *models.Update) {
	h.out(b).Send(ctx, u.Message.Chat.ID, textHelp, tg.WithKeyboard(oneButton(btnWipe, cbWipeAsk)))
}

func (h *handlers) terms(ctx context.Context, b *bot.Bot, u *models.Update) {
	h.out(b).Send(ctx, u.Message.Chat.ID, textTerms)
}

// onOtherMedia tells which media the bot takes.
func (h *handlers) onOtherMedia(ctx context.Context, b *bot.Bot, u *models.Update) {
	text := textNotImage
	if u.Message.Animation != nil || u.Message.Video != nil || u.Message.VideoNote != nil {
		text = textAnimated
	}
	h.out(b).Send(ctx, u.Message.Chat.ID, text)
}

// callback routes the bot's buttons by their prefix.
func (h *handlers) callback(ctx context.Context, b *bot.Bot, u *models.Update) {
	q := u.CallbackQuery
	data := q.Data
	routes := []struct {
		prefix string
		fn     func(context.Context, *bot.Bot, *models.CallbackQuery, string)
	}{
		{cbEmoji, h.onEmojiButton}, {cbMosaic, h.onMosaic}, {cbGrid, h.onGrid},
		{cbBackEmoji, h.onBackToEmoji}, {cbCopy, h.onCopy}, {cbDelSticker, h.onDeleteSticker},
		{cbPack, h.onPack}, {cbMakeCur, h.onMakeCurrent}, {cbRemoveYes, h.onRemoveYes},
		{cbRemove, h.onRemove}, {cbList, h.onList}, {cbBuy, h.onBuy}, {cbTitleCancel, h.onTitleCancel},
		{cbWipeAsk, h.onWipeAsk}, {cbWipeYes, h.onWipeYes}, {cbWipeNo, h.onWipeNo},
	}
	for _, r := range routes {
		if rest, ok := strings.CutPrefix(data, r.prefix); ok {
			r.fn(ctx, b, q, rest)
			return
		}
	}
	h.out(b).Answer(ctx, q.ID)
}

// where is the chat and id of the message a button is on. A message too old
// for Telegram to return gives msg 0: the answer then goes as a new message to
// the user's private chat.
func where(q *models.CallbackQuery) (chat int64, msg int) {
	if q.Message.Message == nil {
		return q.From.ID, 0
	}
	return q.Message.Message.Chat.ID, q.Message.Message.ID
}
