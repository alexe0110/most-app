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

	"github.com/alexe0110/most-app/internal/platform/feedback"
	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// receiptNone is the pick index of the button that writes without a payment.
const receiptNone = "n"

// paySupport is /paysupport, which Telegram requires of bots that take
// payments: the support flow, with the payment the user picks among their own
// newest ones. It does not depend on the Pro offer: buyers keep support when
// sales stop.
func (h *handlers) paySupport(ctx context.Context, b *bot.Bot, upd *models.Update) {
	m := upd.Message
	u, ok := userOf(ctx, m.From)
	if !ok {
		return
	}
	h.feedback.Drop(u.TgID)
	h.st.dropPicks(u.TgID)
	if !h.feedback.Enabled() {
		h.startFeedback(ctx, b, m.Chat.ID, u.TgID, payEntry(textPayFromNone)) // says how to reach support instead
		return
	}
	rs, err := h.Svc.Receipts(ctx, u)
	switch {
	case err != nil:
		// The user can still write; the team sees the payments were not read.
		h.logFailure(ctx, "list receipts", err)
		h.startFeedback(ctx, b, m.Chat.ID, u.TgID, payEntry(textPayFromUnread))
	case len(rs) == 0:
		h.startFeedback(ctx, b, m.Chat.ID, u.TgID, payEntry(textPayFromNone))
	default:
		h.offerReceipts(ctx, b, m.Chat.ID, u.TgID, rs)
	}
}

// payEntry is a payment request with the given header context.
func payEntry(where string) feedback.Entry {
	return feedback.Entry{Source: fbSourcePayment, Context: where, Prompt: textPayPrompt}
}

// offerReceipts asks which payment the request is about. The pick lives in
// memory under a token; its buttons carry an index into it.
func (h *handlers) offerReceipts(ctx context.Context, b *bot.Bot, chat, tgUser int64, rs []stickerbot.Receipt) {
	pick := receiptPick{owner: tgUser, charges: make([]string, len(rs))}
	for i, r := range rs {
		pick.charges[i] = r.ChargeID
	}
	tok := tg.NewToken()
	h.st.receipts.Set(tok, pick)
	out := h.out(b)
	if _, err := out.TrySend(ctx, chat, textPayPick, tg.WithKeyboard(receiptKeyboard(tok, rs))); err != nil {
		out.LogFailure(ctx, slog.LevelWarn, "offer receipts", err)
		h.st.receipts.Delete(tok)
	}
}

// receiptKeyboard lists the payments one per row, then writing without one
// and the cancel.
func receiptKeyboard(tok string, rs []stickerbot.Receipt) *models.InlineKeyboardMarkup {
	rows := make([][]models.InlineKeyboardButton, 0, len(rs)+2)
	for i, r := range rs {
		rows = append(rows, []models.InlineKeyboardButton{button(receiptLabel(r), cbReceipt+tok+":"+strconv.Itoa(i))})
	}
	return keyboard(append(rows,
		[]models.InlineKeyboardButton{button(btnUnlinked, cbReceipt+tok+":"+receiptNone)},
		[]models.InlineKeyboardButton{button(btnCancel, cbFeedbackCancel)},
	)...)
}

// onReceipt starts the payment request with the payment the user picked. The
// pick must be the presser's own and the payment is read again, linked to
// them: the header gets only what the database says now. The pick is taken at
// once, so a double tap acts once; a failed read gives it back.
func (h *handlers) onReceipt(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, rest string) {
	tok, idx, _ := strings.Cut(rest, ":")
	pick, ok := h.st.receipts.TakeIf(tok, func(p receiptPick) bool { return p.owner == q.From.ID })
	if !ok {
		h.staleReceipts(ctx, b, q)
		return
	}
	chat, msg := where(q)
	if idx == receiptNone {
		h.out(b).Answer(ctx, q.ID)
		h.show(ctx, b, chat, msg, btnUnlinked) // the picker keeps the choice made
		h.startFeedback(ctx, b, q.From.ID, q.From.ID, payEntry(textPayFromUnlinked))
		return
	}
	i, err := strconv.Atoi(idx)
	if err != nil || i < 0 || i >= len(pick.charges) {
		h.staleReceipts(ctx, b, q)
		return
	}
	u, ok := userOf(ctx, &q.From)
	if !ok {
		h.receiptFailed(ctx, b, q, tok, pick)
		return
	}
	r, err := h.Svc.Receipt(ctx, u, pick.charges[i])
	switch {
	case errors.Is(err, stickerbot.ErrNotFound): // unlinked since: the data was deleted
		h.staleReceipts(ctx, b, q)
		return
	case err != nil:
		h.logFailure(ctx, "read receipt", err)
		h.receiptFailed(ctx, b, q, tok, pick)
		return
	}
	h.out(b).Answer(ctx, q.ID)
	h.show(ctx, b, chat, msg, fmt.Sprintf(textPayPicked, receiptLabel(r)))
	h.startFeedback(ctx, b, q.From.ID, q.From.ID, payEntry(receiptContext(r)))
}

// receiptFailed puts the pick back after a failure that says nothing about the
// payment, so the next press tries again instead of finding the list stale.
func (h *handlers) receiptFailed(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, tok string, pick receiptPick) {
	h.st.receipts.Set(tok, pick)
	h.out(b).Answer(ctx, q.ID, tg.WithToast(toastFailed))
}

// staleReceipts answers a button of a pick that is gone (used, expired,
// restart) or not the presser's.
func (h *handlers) staleReceipts(ctx context.Context, b *bot.Bot, q *models.CallbackQuery) {
	out := h.out(b)
	out.Answer(ctx, q.ID, tg.WithToast(textPayStale))
	if chat, msg := where(q); msg != 0 {
		out.ClearKeyboard(ctx, chat, msg)
	}
}

// receiptLabel is a payment as its button shows it: «Pro · 99 ⭐ · 21.12.2026»,
// «🧩 ×5 · 49 ⭐ · 21.12.2026».
func receiptLabel(r stickerbot.Receipt) string {
	paid := r.PaidAt.UTC().Format(dateLayout)
	switch {
	case r.Units > 0:
		return fmt.Sprintf(btnReceiptOf, r.Units, r.Amount, paid)
	case r.Product == stickerbot.ProProduct:
		return fmt.Sprintf(btnReceiptPro, r.Amount, paid)
	}
	return fmt.Sprintf(btnReceipt, r.Amount, paid)
}

// receiptContext is what the team reads about the picked payment: only what
// the bot recorded, with the charge id that /refund takes.
func receiptContext(r stickerbot.Receipt) string {
	product := r.Product
	if product == "" {
		product = textFeedbackNoValue
	}
	return fmt.Sprintf(textPayFromReceipt, product, r.Amount, r.PaidAt.UTC().Format(dateLayout), receiptStatus(r), r.ChargeID)
}

// receiptStatus is where the payment stands: refunded, waiting for support, the
// Pro or the mosaics it gave, or a legacy charge without a recorded grant.
func receiptStatus(r stickerbot.Receipt) string {
	used := fmt.Sprintf(textReceiptMosaics, r.Used, r.Units)
	if r.Pending > 0 {
		used += fmt.Sprintf(textReceiptPending, r.Pending)
	}
	switch {
	case !r.RefundedAt.IsZero():
		refunded := fmt.Sprintf(textReceiptRefund, r.RefundedAt.UTC().Format(dateLayout))
		if r.Units > 0 {
			refunded += "; " + used
		}
		return refunded
	case r.Issue != "":
		return fmt.Sprintf(textReceiptCase, r.Issue)
	case !r.Grant.IsZero():
		return fmt.Sprintf(textReceiptPro, r.Grant.End.UTC().Format(dateLayout))
	case r.Units > 0:
		return used
	}
	return textReceiptNoGrant
}
