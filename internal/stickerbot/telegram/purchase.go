package telegram

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// days is a period in whole days: «30 дней».
func days(d time.Duration) string {
	n := int(d / (24 * time.Hour))
	return fmt.Sprintf("%d\u00a0%s", n, plural(n, dayOne, dayFew, dayMany))
}

// mosaicsText is a number of mosaics: «5 мозаик».
func mosaicsText(n int) string {
	return fmt.Sprintf("%d %s", n, plural(n, mosaicOne, mosaicFew, mosaicMany))
}

// offerRows are the buttons that ask for an invoice, one offer per row.
func offerRows(offers []stickerbot.Offer, entry stickerbot.InvoiceEntry) [][]models.InlineKeyboardButton {
	rows := make([][]models.InlineKeyboardButton, len(offers))
	for i, o := range offers {
		stars := plural(o.Price, starOne, starFew, starMany)
		label := fmt.Sprintf(btnBuy, o.Price, stars)
		if o.Units > 0 {
			label = fmt.Sprintf(btnBuyMosaics, o.Units, plural(o.Units, mosaicOne, mosaicFew, mosaicMany), o.Price, stars)
		}
		rows[i] = []models.InlineKeyboardButton{button(label, buyData(o.Product, entry))}
	}
	return rows
}

// buyData names the product a button sells and the screen it is on.
func buyData(product string, entry stickerbot.InvoiceEntry) string {
	return cbBuy + ":" + product + ":" + string(entry)
}

// parseBuyData reads what buyData writes after cbBuy. "" is a button from when
// only Pro was sold: it does not name its screen.
func parseBuyData(rest string) (product string, entry stickerbot.InvoiceEntry, ok bool) {
	if rest == "" {
		return stickerbot.ProProduct, "", true
	}
	parts := strings.Split(rest, ":")
	if len(parts) != 3 || parts[0] != "" {
		return "", "", false
	}
	switch entry = stickerbot.InvoiceEntry(parts[2]); entry {
	case stickerbot.EntryCommand, stickerbot.EntryLimit, stickerbot.EntryStart:
		return parts[1], entry, true
	}
	return "", "", false
}

// invoiceOf is the Telegram invoice for an order.
func invoiceOf(o stickerbot.Order) tg.StarsInvoice {
	inv := tg.StarsInvoice{Payload: o.Payload, Amount: o.Offer.Price, StartParameter: startPro}
	if o.Offer.Units > 0 {
		noun := plural(o.Offer.Units, mosaicOne, mosaicFew, mosaicMany)
		inv.Title, inv.Description = fmt.Sprintf(textInvoiceMosaics, o.Offer.Units, noun), textInvoiceMosaicsDesc
		inv.Label = mosaicsText(o.Offer.Units)
		return inv
	}
	inv.Title, inv.Description = textInvoiceTitle, fmt.Sprintf(textInvoiceDesc, days(o.Offer.Period))
	inv.Label = fmt.Sprintf(textInvoiceLabel, days(o.Offer.Period))
	return inv
}

// balance is what the user can make mosaics with, a line for each part they
// have; "" for Pro with nothing else.
func balance(st stickerbot.ProStatus) string {
	var lines []string
	pro := !st.Until.IsZero()
	if !pro {
		lines = append(lines, fmt.Sprintf(textBalanceFree, st.FreeLeft, stickerbot.FreeMosaics, days(stickerbot.FreeWindow)))
	}
	switch {
	case st.PaidLeft > 0 && pro:
		lines = append(lines, fmt.Sprintf(textBalancePaidPro, st.PaidLeft))
	case st.PaidLeft > 0:
		lines = append(lines, fmt.Sprintf(textBalancePaid, st.PaidLeft))
	}
	if st.Pending > 0 {
		lines = append(lines, fmt.Sprintf(textBalancePending, st.Pending))
	}
	return strings.Join(lines, "\n")
}

// paragraphs joins the parts of a message that are not empty.
func paragraphs(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "\n\n")
}

// showPurchase tells the payer what a settled charge gave them, what they have
// now and the way on: back to the mosaic they were looking at, if its draft is
// alive. A balance that cannot be read is left out: the purchase stands anyway.
func (h *handlers) showPurchase(ctx context.Context, b *bot.Bot, u stickerbot.User, st stickerbot.Settlement) {
	head := fmt.Sprintf(textPaid, st.ProUntil.UTC().Format(dateLayout))
	switch {
	case st.Payment.Units > 0 && st.Added:
		head = fmt.Sprintf(textPaidMosaics, mosaicsText(st.Payment.Units))
	case st.Payment.Units > 0:
		head = textPaidAgain
	}
	has := ""
	plan, err := h.Svc.Status(ctx, u)
	if err != nil {
		h.logFailure(ctx, "status after a payment", err)
	} else {
		has = balance(plan)
	}
	next, opts := textPaidNext, []tg.MsgOpt(nil)
	if tok, d, ok := h.openMosaic(u.TgID); ok {
		next = textPaidBack
		opts = append(opts, tg.WithKeyboard(oneButton(btnToMosaic, cbGrid+gridData(tok, d.grid)+gridBelow)))
	}
	h.out(b).Send(ctx, u.TgID, paragraphs(head, has, next), opts...)
}

// openMosaic is the user's newest picture if they have seen its mosaic.
func (h *handlers) openMosaic(user int64) (tok string, d draft, ok bool) {
	tok, _ = h.st.last.Get(user) // without one there is no draft either
	d, ok = h.st.peek(tok, user)
	return tok, d, ok && d.grid.Valid()
}

// refundOf names what a purchase was, as the Stars are returned for it.
func refundOf(p stickerbot.Payment) string {
	if p.Units == 0 {
		return textPro
	}
	return fmt.Sprintf("%d %s", p.Units, plural(p.Units, refundOne, refundFew, refundMany))
}

// refundReply tells the admin what a refund took back from the payer.
func refundReply(r stickerbot.Refund) string {
	p := r.Payment
	switch {
	case p.User == "":
		return textRefundedStars
	case p.Issue != "":
		return textRefundedCase
	case p.Units > 0:
		return mosaicsRefunded(r)
	case r.ProUntil.IsZero():
		return textRefundedOff
	}
	return fmt.Sprintf(textRefunded, r.ProUntil.UTC().Format(dateLayout))
}

// mosaicsRefunded tells the admin what became of a refunded purchase of mosaics.
func mosaicsRefunded(r stickerbot.Refund) string {
	text := fmt.Sprintf(textRefundedMosaics, refundOf(r.Payment), r.Used, r.TakenBack())
	if r.Pending > 0 {
		text += fmt.Sprintf(textRefundPending, r.Pending)
	}
	if r.Used > 0 {
		text += textRefundedMade
	}
	return text
}

// refundNotice tells the payer what a refund took and what they still have, or
// only that the Stars are back when that cannot be read. A charge that gave
// nothing, or came after its refund so that the purchase is not known, has only
// its Stars to speak of.
func (h *handlers) refundNotice(ctx context.Context, from *models.User, r stickerbot.Refund) string {
	p := r.Payment
	if p.Issue != "" || p.Payload == "" {
		return textRefundNoticePlain
	}
	text := fmt.Sprintf(textRefundNoticeFor, refundOf(p))
	u, ok := userOf(ctx, from)
	if !ok || p.User == "" { // bought by an account since deleted, with all it had
		return text
	}
	st, err := h.Svc.Status(ctx, u)
	switch {
	case err != nil:
		h.logFailure(ctx, "refund notice status", err)
		return text
	case p.Units > 0:
		return text + mosaicsAfterRefund(r, st.PaidLeft)
	case st.Until.IsZero():
		return textRefundNoticeOff
	}
	return fmt.Sprintf(textRefundNotice, st.Until.UTC().Format(dateLayout))
}

// mosaicsAfterRefund is what stays of a refunded purchase of mosaics, what is not
// known yet, what is gone and what other purchases have left.
func mosaicsAfterRefund(r stickerbot.Refund, others int) string {
	var text string
	if r.Used > 0 {
		text += textRefundNoticeMade
	}
	if r.Pending > 0 {
		text += fmt.Sprintf(textRefundPending, r.Pending)
	}
	if taken := r.TakenBack(); taken > 0 {
		text += fmt.Sprintf(textRefundNoticeTaken, taken)
	}
	if others > 0 {
		text += fmt.Sprintf(textRefundNoticeOther, others)
	}
	return text
}
