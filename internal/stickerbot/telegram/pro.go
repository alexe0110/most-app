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

// pro is /pro: the plan and the offer.
func (h *handlers) pro(ctx context.Context, b *bot.Bot, upd *models.Update) {
	m := upd.Message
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
	name := h.Svc.BotUsername()
	if !st.Until.IsZero() {
		out.Send(ctx, m.Chat.ID, fmt.Sprintf(textProOn, st.Until.UTC().Format(dateLayout), name),
			tg.WithKeyboard(oneButton(fmt.Sprintf(btnExtend, stickerbot.ProPrice), cbBuy)))
		return
	}
	out.Send(ctx, m.Chat.ID, fmt.Sprintf(textProOff, stickerbot.ProPrice, stickerbot.FreeMosaics, name),
		tg.WithKeyboard(oneButton(fmt.Sprintf(btnBuy, stickerbot.ProPrice), cbBuy)))
}

// onBuy sends the Stars invoice for Pro.
func (h *handlers) onBuy(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, _ string) {
	out := h.out(b)
	err := out.TrySendStarsInvoice(ctx, q.From.ID, tg.StarsInvoice{
		Title: textInvoiceTitle, Description: textInvoiceDesc, Payload: stickerbot.InvoicePayload(q.From.ID),
		Label: textInvoiceLabel, Amount: stickerbot.ProPrice, StartParameter: startPro,
	})
	if err != nil {
		out.LogFailure(ctx, logLevel(err), "send invoice", err)
		out.Answer(ctx, q.ID, tg.WithToast(textFailed))
		return
	}
	out.Answer(ctx, q.ID)
}

// onPreCheckout confirms a payment about to be charged if it is the current
// offer issued to this payer and the bot can record it now; Telegram waits
// for the answer up to 10 seconds.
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
	cancel()
	reason := ""
	switch {
	case errors.Is(err, stickerbot.ErrBadOrder):
		reason = textOrderStale
	case err != nil:
		h.Log.WarnContext(ctx, "pre-checkout storage not ready", "err", err)
		reason = textCheckoutBusy
	}
	h.out(b).AnswerPreCheckout(ctx, q.ID, reason)
}

// onPayment records a successful payment and turns Pro on. A failure here is a
// paid user without Pro: it is logged at Error with the charge id, the key to
// find and refund the payment. The payer is answered privately: the message
// may come from any chat.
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
		st, err = h.Svc.CompletePayment(ctx, stickerbot.Payment{
			User: u.ID, TgUserID: u.TgID, ChargeID: sp.TelegramPaymentChargeID,
			Payload: sp.InvoicePayload, Currency: sp.Currency, Amount: sp.TotalAmount,
		})
	}
	switch {
	case errors.Is(err, stickerbot.ErrAlreadyRefunded):
		out.Send(ctx, payer, textRefundTwice)
	case err != nil:
		// The admin refunds it with /refund <charge_id> <tg_user_id>.
		h.Log.ErrorContext(ctx, "record payment", "err", err,
			"charge_id", sp.TelegramPaymentChargeID, "tg_user_id", payer)
		out.Send(ctx, payer, textPaidFailed)
	case st.Payment.Issue != "":
		out.Send(ctx, payer, textPaidCase)
	case st.ProUntil.IsZero():
		out.Send(ctx, payer, textPaidAgain)
	default:
		out.Send(ctx, payer, fmt.Sprintf(textPaid, st.ProUntil.UTC().Format(dateLayout)))
	}
}

// onRefunded applies a refund Telegram reports through RecordRefund, the same
// idempotent path as the admin's /refund and reconciliation, and tells the
// payer their plan privately. A refund applies by charge id: what was refunded
// is not checked.
func (h *handlers) onRefunded(ctx context.Context, b *bot.Bot, upd *models.Update) {
	m := upd.Message
	charge := m.RefundedPayment.TelegramPaymentChargeID
	if m.From == nil {
		h.Log.ErrorContext(ctx, "refund without a payer", "charge_id", charge)
		return
	}
	_, err := h.Svc.RecordRefund(ctx, charge, m.From.ID)
	if err != nil && !errors.Is(err, stickerbot.ErrAlreadyRefunded) {
		// Telegram shows the payer its own refund message; the next
		// reconciliation pass applies the refund within minutes.
		h.Log.ErrorContext(ctx, "record refunded payment", "err", err, "charge_id", charge, "tg_user_id", m.From.ID)
		return
	}
	h.out(b).Send(ctx, m.From.ID, h.refundNotice(ctx, m.From))
}

// refundNotice tells the payer their plan after a refund, or only that the
// Stars are back when the plan cannot be read.
func (h *handlers) refundNotice(ctx context.Context, from *models.User) string {
	u, ok := userOf(ctx, from)
	if !ok {
		return textRefundNoticePlain
	}
	st, err := h.Svc.Status(ctx, u)
	if err != nil {
		h.logFailure(ctx, "refund notice status", err)
		return textRefundNoticePlain
	}
	if st.Until.IsZero() {
		return textRefundNoticeOff
	}
	return fmt.Sprintf(textRefundNotice, st.Until.UTC().Format(dateLayout))
}

// support is /paysupport, which Telegram requires of bots that take payments.
func (h *handlers) support(ctx context.Context, b *bot.Bot, upd *models.Update) {
	h.out(b).Send(ctx, upd.Message.Chat.ID, fmt.Sprintf(textSupport, h.Support))
}

// refund is the admin's /refund <charge id>. For anyone else the command does
// not exist.
func (h *handlers) refund(ctx context.Context, b *bot.Bot, upd *models.Update) {
	m := upd.Message
	out := h.out(b)
	if h.AdminTgID == 0 || m.From == nil || m.From.ID != h.AdminTgID {
		out.Send(ctx, m.Chat.ID, textHelp)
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
	case err == nil && r.Payment.User == "":
		h.Log.InfoContext(ctx, "unrecorded payment refunded", "charge_id", args[1])
		out.Send(ctx, m.Chat.ID, textRefundedStars)
	case err == nil && r.ProUntil.IsZero():
		h.Log.InfoContext(ctx, "payment refunded", "charge_id", args[1])
		out.Send(ctx, m.Chat.ID, textRefundedOff)
	case err == nil:
		h.Log.InfoContext(ctx, "payment refunded", "charge_id", args[1])
		out.Send(ctx, m.Chat.ID, fmt.Sprintf(textRefunded, r.ProUntil.UTC().Format(dateLayout)))
	case errors.Is(err, stickerbot.ErrAlreadyRefunded):
		out.Send(ctx, m.Chat.ID, textRefundTwice)
	case errors.Is(err, stickerbot.ErrNotFound):
		out.Send(ctx, m.Chat.ID, textRefundUnknown)
	default:
		h.Log.Log(ctx, slog.LevelError, "refund payment", "err", err, "charge_id", args[1])
		out.Send(ctx, m.Chat.ID, explain(err).text)
	}
}
