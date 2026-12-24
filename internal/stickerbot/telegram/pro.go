package telegram

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// dateLayout shows when Pro ends. Dates are UTC: the bot does not know the
// user's time zone, and a day either way does not matter for a 30-day period.
const dateLayout = "02.01.2006"

// checkoutTimeout bounds the checks before a payment is charged: Telegram
// waits up to 10 s for the answer, and the rest is left for
// answerPreCheckoutQuery.
const checkoutTimeout = 2 * time.Second

// startPro is the /start parameter of an invoice's Pay button in a forwarded
// copy: an invoice is bound to its payer, so whoever presses it lands on /pro
// and gets an invoice of their own.
const startPro = "pro"

// pro is /pro: what the user has and what they can buy.
func (h *handlers) pro(ctx context.Context, b *bot.Bot, upd *models.Update) {
	h.showPro(ctx, b, upd.Message, stickerbot.EntryCommand)
}

// showPro is /pro as entry opened it. Mosaics by the piece are offered without
// Pro only: with it they would buy nothing.
func (h *handlers) showPro(ctx context.Context, b *bot.Bot, m *models.Message, entry stickerbot.InvoiceEntry) {
	out := h.out(b)
	u, ok := userOf(ctx, m.From)
	if !ok {
		return
	}
	st, err := h.Svc.Status(ctx, u)
	if err != nil {
		h.logFailure(ctx, "pro status", err)
		out.Send(ctx, m.Chat.ID, explain(err).text)
		return
	}
	name, offer := h.Svc.BotUsername(), stickerbot.ProOffer()
	text := fmt.Sprintf(textProOff, offer.Price, days(offer.Period), stickerbot.FreeMosaics, days(stickerbot.FreeWindow), name)
	if !st.Until.IsZero() {
		text = fmt.Sprintf(textProOn, st.Until.UTC().Format(dateLayout), name, days(offer.Period))
	}
	text = paragraphs(text, balance(st))
	if note := h.purchaseNote(ctx, u.TgID); note != "" {
		out.Send(ctx, m.Chat.ID, paragraphs(text, note))
		return
	}
	if !st.Until.IsZero() {
		out.Send(ctx, m.Chat.ID, text,
			tg.WithKeyboard(oneButton(fmt.Sprintf(btnExtend, offer.Price), buyData(offer.Product, entry))))
		return
	}
	pieces := h.Svc.MosaicOffers()
	if len(pieces) > 0 {
		text += textProPieces
	}
	out.Send(ctx, m.Chat.ID, text,
		tg.WithKeyboard(keyboard(offerRows(append([]stickerbot.Offer{offer}, pieces...), entry)...)))
}

// onBuy sends the Stars invoice for the product of the button. A product no
// longer on sale is refused here already, not at the checkout, and nothing is sold
// while an earlier charge of the user is unresolved, whatever the button and
// however old it is.
func (h *handlers) onBuy(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, rest string) {
	out := h.out(b)
	product, entry, ok := parseBuyData(rest)
	order, err := h.Svc.Order(product, q.From.ID)
	if !ok || err != nil { // ErrNotOnSale is the only error
		out.Answer(ctx, q.ID, tg.WithToast(textNotOnSale))
		return
	}
	note, err := h.purchaseBlock(ctx, q.From.ID)
	if err != nil {
		// Refused, and openly: it is not known whether an earlier charge is
		// unresolved, and a bot that cannot read its payments could not record
		// this one either.
		h.logFailure(ctx, "check for an unresolved charge", err)
		out.Answer(ctx, q.ID, tg.WithToast(toastCheckoutBusy))
		return
	}
	if note != "" { // a message, not a toast: it leads to /paysupport
		out.Answer(ctx, q.ID)
		out.Send(ctx, q.From.ID, note)
		return
	}
	if err := out.TrySendStarsInvoice(ctx, q.From.ID, invoiceOf(order)); err != nil {
		out.LogFailure(ctx, slog.LevelWarn, "send invoice", err)
		out.Answer(ctx, q.ID, tg.WithToast(textInvoiceFailed))
		return
	}
	out.Answer(ctx, q.ID)
	u, _ := userOf(ctx, &q.From) // without a user the event is anonymous
	h.Svc.Track(ctx, stickerbot.Event{User: u.ID, Name: stickerbot.EventInvoiceSent, Props: stickerbot.EventProps{
		Entry: entry, Product: order.Offer.Product,
	}})
}

// onPreCheckout confirms a payment about to be charged if it is for an offer on
// sale issued to this payer, no earlier charge of theirs is unresolved (the
// invoice may be older than that) and the bot can record it now; Telegram waits
// for the answer up to 10 seconds. The event of a refusal comes after the answer and
// names no user: a checkout does not look the payer up.
func (h *handlers) onPreCheckout(ctx context.Context, b *bot.Bot, upd *models.Update) {
	q := upd.PreCheckoutQuery
	var payer int64
	if q.From != nil {
		payer = q.From.ID
	}
	checkCtx, cancel := context.WithTimeout(ctx, checkoutTimeout)
	err := h.Svc.Checkout(checkCtx, stickerbot.Checkout{
		Payload: q.InvoicePayload, Currency: q.Currency, Amount: q.TotalAmount, Payer: payer,
	})
	unresolved := ""
	if err == nil {
		unresolved, err = h.purchaseBlock(checkCtx, payer)
	}
	cancel()
	reason, why := "", stickerbot.RejectReason("")
	switch {
	case errors.Is(err, stickerbot.ErrBadOrder):
		reason, why = textOrderStale, stickerbot.RejectStaleOffer
	case err != nil:
		h.Log.WarnContext(ctx, "pre-checkout storage not ready", "err", err)
		reason, why = textCheckoutBusy, stickerbot.RejectUnavailable
	case unresolved != "":
		reason, why = textOrderHeld, stickerbot.RejectUnresolved
	}
	h.out(b).AnswerPreCheckout(ctx, q.ID, reason)
	if why != "" {
		h.Svc.Track(ctx, stickerbot.Event{Name: stickerbot.EventCheckoutRejected, Props: stickerbot.EventProps{Reason: why}})
	}
}

// onPayment records a successful payment and gives what it bought. A failure
// here is a paid user without the purchase: it is logged at Error with the
// charge id, the key to find and refund the payment. The payer is answered
// privately: the message may come from any chat.
func (h *handlers) onPayment(ctx context.Context, b *bot.Bot, upd *models.Update) {
	m := upd.Message
	sp := m.SuccessfulPayment
	if m.From == nil {
		h.Log.ErrorContext(ctx, "payment without a payer", "charge_id", sp.TelegramPaymentChargeID)
		return
	}
	payer, out := m.From.ID, h.out(b)
	u, ok := userOf(ctx, m.From)
	var st stickerbot.Settlement
	err := errors.New("no user in context")
	if ok {
		p := paymentOf(tg.PaymentCharge(u.TgID, *sp))
		p.User = u.ID
		st, err = h.Svc.CompletePayment(ctx, p)
	}
	ctx, cancel := replyCtx(ctx) // the charge may be recorded after the update expired
	defer cancel()
	switch {
	case errors.Is(err, stickerbot.ErrAlreadyRefunded):
		out.Send(ctx, payer, textRefundTwice)
	case err != nil:
		// The admin refunds it with /refund <charge_id> <tg_user_id>.
		h.Log.ErrorContext(ctx, "record payment", "err", err,
			"charge_id", sp.TelegramPaymentChargeID, "tg_user_id", payer)
		h.missed.add(sp.TelegramPaymentChargeID, payer) // no invoice until it is recorded
		out.Send(ctx, payer, textPaidFailed)
	case st.Payment.Issue != "":
		out.Send(ctx, payer, textPaidCase)
	case !st.Payment.HasMosaics() && st.ProUntil.IsZero():
		out.Send(ctx, payer, textPaidAgain)
	default:
		h.showPurchase(ctx, b, u, st)
	}
}

// onRefunded applies a refund Telegram reports through RecordRefund, the same
// idempotent path as the admin's /refund and reconciliation, and tells the
// payer privately what is left. A refund applies by charge id: what was refunded
// is not checked.
func (h *handlers) onRefunded(ctx context.Context, b *bot.Bot, upd *models.Update) {
	m := upd.Message
	charge := m.RefundedPayment.TelegramPaymentChargeID
	if m.From == nil {
		h.Log.ErrorContext(ctx, "refund without a payer", "charge_id", charge)
		return
	}
	r, err := h.Svc.RecordRefund(ctx, charge, m.From.ID)
	if err != nil && !errors.Is(err, stickerbot.ErrAlreadyRefunded) {
		// Telegram shows the payer its own refund message; the next
		// reconciliation pass applies the refund within minutes.
		h.Log.ErrorContext(ctx, "record refunded payment", "err", err, "charge_id", charge, "tg_user_id", m.From.ID)
		return
	}
	h.out(b).Send(ctx, m.From.ID, h.refundNotice(ctx, m.From, r))
}

// refund is the admin's /refund <charge id>. For anyone else the command does
// not exist.
func (h *handlers) refund(ctx context.Context, b *bot.Bot, upd *models.Update) {
	m := upd.Message
	out := h.out(b)
	if h.AdminTgID == 0 || m.From == nil || m.From.ID != h.AdminTgID {
		h.sendHelp(ctx, b, m.Chat.ID)
		return
	}
	args := strings.Fields(m.Text)
	var payer int64
	if len(args) == 3 {
		id, err := strconv.ParseInt(args[2], 10, 64)
		if err != nil || id <= 0 {
			args = nil
		}
		payer = id
	}
	if len(args) != 2 && len(args) != 3 {
		out.Send(ctx, m.Chat.ID, textRefundUsage)
		return
	}
	r, err := h.Svc.Refund(ctx, args[1], payer)
	switch {
	case err == nil:
		h.Log.InfoContext(ctx, "payment refunded", "charge_id", args[1], "linked", r.Payment.User != "")
		out.Send(ctx, m.Chat.ID, refundReply(r))
	case errors.Is(err, stickerbot.ErrAlreadyRefunded):
		out.Send(ctx, m.Chat.ID, textRefundTwice)
	case errors.Is(err, stickerbot.ErrNotFound):
		out.Send(ctx, m.Chat.ID, textRefundUnknown)
	default:
		h.Log.Log(ctx, slog.LevelError, "refund payment", "err", err, "charge_id", args[1])
		out.Send(ctx, m.Chat.ID, explain(err).text)
	}
}
