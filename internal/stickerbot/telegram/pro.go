package telegram

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// dateLayout shows when Pro ends. Dates are UTC: the bot does not know the
// user's time zone, and a day either way does not matter for a 30-day period.
const dateLayout = "02.01.2006"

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
		Label: textInvoiceLabel, Amount: stickerbot.ProPrice,
	})
	if err != nil {
		out.LogFailure(ctx, logLevel(err), "send invoice", err)
		out.Answer(ctx, q.ID, tg.WithToast(textFailed))
		return
	}
	out.Answer(ctx, q.ID)
}

// onPreCheckout confirms a payment about to be charged if it is the current
// offer issued to this payer; Telegram waits for the answer up to 10 seconds.
func (h *handlers) onPreCheckout(ctx context.Context, b *bot.Bot, upd *models.Update) {
	q := upd.PreCheckoutQuery
	var payer int64
	if q.From != nil {
		payer = q.From.ID
	}
	reason := ""
	if err := stickerbot.CheckCheckout(q.InvoicePayload, q.Currency, q.TotalAmount, payer); err != nil {
		reason = textOrderStale
	}
	h.out(b).AnswerPreCheckout(ctx, q.ID, reason)
}

// onPayment records a successful payment and turns Pro on. A failure here is a
// paid user without Pro: it is logged at Error with the charge id, the key to
// find and refund the payment.
func (h *handlers) onPayment(ctx context.Context, b *bot.Bot, upd *models.Update) {
	m := upd.Message
	sp := m.SuccessfulPayment
	out := h.out(b)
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
		out.Send(ctx, m.Chat.ID, textRefundTwice)
	case err != nil:
		// The admin refunds it with /refund <charge_id> <tg_user_id>.
		h.Log.ErrorContext(ctx, "record payment", "err", err,
			"charge_id", sp.TelegramPaymentChargeID, "tg_user_id", m.From.ID)
		out.Send(ctx, m.Chat.ID, textPaidFailed)
	case st.Payment.Issue != "":
		out.Send(ctx, m.Chat.ID, textPaidCase)
	case st.ProUntil.IsZero():
		out.Send(ctx, m.Chat.ID, textPaidAgain)
	default:
		out.Send(ctx, m.Chat.ID, fmt.Sprintf(textPaid, st.ProUntil.UTC().Format(dateLayout)))
	}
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
