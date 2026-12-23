// Package telegram is the Telegram adapter of Most Stickers: the inbound
// handlers that turn updates into stickerbot.Service calls, and the outbound
// adapters (Files, Sets, Payments) over the Bot API.
package telegram

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/feedback"
	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// Deps are the collaborators of the inbound adapter.
type Deps struct {
	Log *slog.Logger
	Svc *stickerbot.Service
	// Support is the non-personal fallback contact (an email or a support
	// channel): it is shown where a request could not reach the support chat.
	Support string
	// FeedbackChatID is the support chat of /feedback and /paysupport; zero
	// turns sending requests off, and the fallback contact is shown instead.
	FeedbackChatID int64
	// AlbumTimer times the end of an album and runs its batch, outside the update
	// handlers; nil: time.AfterFunc. Tests pass a manual one.
	AlbumTimer feedback.AfterFunc
	// AdminTgID may use /refund; zero turns the command off.
	AdminTgID int64
	// MosaicMessage also sends a finished mosaic as a message of custom emoji.
	// Bots may use custom emoji only while the bot's owner has Telegram Premium;
	// without it the user is told how to put the message together.
	MosaicMessage bool
}

// handlers holds the adapter's state: drafts waiting for the user's choice,
// users who are typing a pack title, rename previews, payment picks and albums,
// the support desk and the charges it failed to record.
// All of it is memory only (see stores.go and unresolved.go).
type handlers struct {
	Deps
	st       *stores
	groups   *tg.Groups[albumKey, collected] // albums whose parts are arriving
	feedback *feedback.Desk
	missed   missedCharges
}

func newHandlers(deps Deps) *handlers {
	if deps.AlbumTimer == nil {
		deps.AlbumTimer = func(d time.Duration, f func()) func() bool { return time.AfterFunc(d, f).Stop }
	}
	return &handlers{
		Deps: deps, st: newStores(time.Now), groups: newAlbumGroups(tg.AfterFunc(deps.AlbumTimer)), feedback: newFeedbackDesk(deps),
		missed: newMissedCharges(time.Now),
	}
}

// Register returns a reset to run between drained intake leases.
// It wires the handlers onto b. Order matters, the first match wins:
// commands, payment updates, then a user in the support mode, whose next
// message is a request and nothing else, and the team's replies in the support
// chat; then buttons, messages by what they carry, and plain text last. route
// repeats the order of the last handlers: keep the two in sync.
func Register(b *bot.Bot, deps Deps) func() {
	h := newHandlers(deps)
	for cmd, fn := range map[string]bot.HandlerFunc{
		"start": h.start, "help": h.help, "packs": h.packs, "newpack": h.newPack,
		"pro": h.pro, "terms": h.terms, "refund": h.refund,
	} {
		b.RegisterHandler(bot.HandlerTypeMessageText, cmd, bot.MatchTypeCommandStartOnly, h.leavingFeedback(fn))
	}
	b.RegisterHandler(bot.HandlerTypeMessageText, "feedback", bot.MatchTypeCommandStartOnly, h.feedbackCmd)
	b.RegisterHandler(bot.HandlerTypeMessageText, "paysupport", bot.MatchTypeCommandStartOnly, h.paySupport)
	// Payment updates come before the support mode: a charge is never a request.
	b.RegisterHandlerMatchFunc(ownsPayment, h.onPayment)
	b.RegisterHandlerMatchFunc(ownsRefund, h.onRefunded)
	b.RegisterHandlerMatchFunc(ownsPreCheckout, h.onPreCheckout)
	b.RegisterHandlerMatchFunc(h.feedback.Owns, h.feedback.OnMessage)
	b.RegisterHandlerMatchFunc(h.feedback.OwnsReply, h.onFeedbackReply)
	b.RegisterHandlerMatchFunc(ownsCallback, h.callback)
	b.RegisterHandlerMatchFunc(ownsSticker, h.onSticker)
	b.RegisterHandlerMatchFunc(ownsAlbum, h.onAlbumPart)       // before other media: an album gets one answer
	b.RegisterHandlerMatchFunc(ownsOtherMedia, h.onOtherMedia) // before images: an animation also carries a document
	b.RegisterHandlerMatchFunc(ownsImage, h.onImage)
	b.RegisterHandlerMatchFunc(ownsText, h.onText)
	return func() {
		h.feedback.Reset()
		h.groups.Drop(func(albumKey) bool { return true })
		h.st = newStores(time.Now)
		// h.missed stays: it is no dialogue, and it is checked against the database
		// each time, so what another process has done meanwhile cannot make it stale.
	}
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
		{Command: "feedback", Description: cmdDescFeedback},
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
	if u.Message.From != nil {
		unlock, locked := h.st.lock(ctx, u.Message.From.ID)
		if !locked {
			return
		}
		h.st.titles.Delete(u.Message.From.ID)
		unlock()
	}
	if _, arg, _ := strings.Cut(u.Message.Text, " "); strings.TrimSpace(arg) == startPro {
		h.showPro(ctx, b, u.Message, stickerbot.EntryStart)
		return
	}
	h.out(b).Send(ctx, u.Message.Chat.ID, textStart)
}

func (h *handlers) help(ctx context.Context, b *bot.Bot, u *models.Update) {
	h.sendHelp(ctx, b, u.Message.Chat.ID)
}

// sendHelp is the one way to show the help: its text names the button.
func (h *handlers) sendHelp(ctx context.Context, b *bot.Bot, chat int64) {
	h.out(b).Send(ctx, chat, textHelp, tg.WithKeyboard(oneButton(btnWipe, cbWipeAsk)))
}

// terms are /terms. Those of mosaics by the piece are for who can buy them or has
// some left, since what is bought keeps working once the sales stop.
func (h *handlers) terms(ctx context.Context, b *bot.Bot, u *models.Update) {
	pieces := len(h.Svc.MosaicOffers()) > 0
	if user, ok := userOf(ctx, u.Message.From); ok && !pieces {
		st, err := h.Svc.Status(ctx, user)
		if err != nil {
			h.logFailure(ctx, "status for the terms", err)
		}
		pieces = st.PaidLeft > 0
	}
	mosaics := ""
	if pieces {
		mosaics = textTermsMosaics
	}
	h.out(b).Send(ctx, u.Message.Chat.ID, fmt.Sprintf(textTerms, days(stickerbot.ProPeriod), mosaics))
}

// onOtherMedia tells which media the bot takes.
func (h *handlers) onOtherMedia(ctx context.Context, b *bot.Bot, u *models.Update) {
	text := textNotImage
	if u.Message.Animation != nil || u.Message.Video != nil || u.Message.VideoNote != nil {
		text = textAnimated
	}
	h.out(b).Send(ctx, u.Message.Chat.ID, text)
}

// route is what handles the buttons whose data starts with prefix.
type route struct {
	prefix string
	fn     func(context.Context, *bot.Bot, *models.CallbackQuery, string)
}

// routes lists the bot's buttons; no prefix may begin with another.
func (h *handlers) routes() []route {
	return []route{
		{cbEmoji, h.onEmojiButton}, {cbRetryEmoji, h.onRetryEmoji}, {cbMosaic, h.onMosaic}, {cbGrid, h.onGrid},
		{cbMakeMosaic, h.onMakeMosaic},
		{cbRetryView, h.onRetryPreview}, {cbAdd, h.onAdd}, {cbImageCancel, h.onImageCancel},
		{cbBackEmoji, h.onBackToEmoji}, {cbCopy, h.onCopy}, {cbDelSticker, h.onDeleteSticker},
		{cbPack, h.onPack}, {cbMakeCur, h.onMakeCurrent}, {cbRemoveYes, h.onRemoveYes},
		{cbRemove, h.onRemove}, {cbList, h.onList}, {cbBuy, h.onBuy}, {cbTitleCancel, h.onTitleCancel},
		{cbWipeAsk, h.onWipeAsk}, {cbWipeYes, h.onWipeYes}, {cbWipeNo, h.onWipeNo},
		{cbFeedbackCancel, h.onFeedbackCancel}, {cbReceipt, h.onReceipt},
		{cbRename, h.onRename}, {cbRenameSave, h.onRenameSave}, {cbRenameCancel, h.onRenameCancel},
		{cbCover, h.onCover}, {cbCoverRow, h.onCoverRow}, {cbCoverTile, h.onCoverTile},
		{cbCoverReset, h.onCoverReset}, {cbCoverSticker, h.onCoverSticker},
		{cbAlbumEmoji, h.onAlbumEmoji}, {cbAlbumCancel, h.onAlbumCancel},
		{cbAlbumStop, h.onAlbumStop}, {cbAlbumRetry, h.onAlbumRetry},
	}
}

// callback routes the bot's buttons by their prefix.
func (h *handlers) callback(ctx context.Context, b *bot.Bot, u *models.Update) {
	q := u.CallbackQuery
	data := q.Data
	if !strings.HasPrefix(data, cbFeedbackCancel) && !strings.HasPrefix(data, cbReceipt) {
		h.feedback.Drop(q.From.ID) // any other button abandons the support prompt
	}
	for _, r := range h.routes() {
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
