package tg

import (
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/stars"
)

// PaymentCharge reads a live successful_payment into the facts of its charge.
// payer is the update's sender: Telegram puts it on the message, not on the
// payment.
func PaymentCharge(payer int64, sp models.SuccessfulPayment) stars.Charge {
	c := stars.Charge{
		ID: sp.TelegramPaymentChargeID, Payer: payer, Payload: sp.InvoicePayload,
		Currency: sp.Currency, Amount: sp.TotalAmount,
		Recurring: sp.IsRecurring, FirstRecurring: sp.IsFirstRecurring, Source: stars.SourceUpdate,
	}
	if sp.SubscriptionExpirationDate > 0 {
		c.ExpiresAt = time.Unix(int64(sp.SubscriptionExpirationDate), 0).UTC()
	}
	return c
}

// ledgerCharge reads a ledger transaction: the bot's refund of a charge (the
// transaction keeps the charge's id, and the payer is its receiver) or a
// user's payment of one of the bot's invoices. ok is false for anything else.
// A charge the bot cannot have priced, fractional or a subscription, keeps
// those facts: the bot decides what it buys.
func ledgerCharge(tx models.StarTransaction) (stars.Charge, bool) {
	if tx.ID == "" {
		return stars.Charge{}, false
	}
	if tx.Receiver != nil {
		if tx.Receiver.User == nil {
			return stars.Charge{}, false
		}
		return stars.Charge{ID: tx.ID, Payer: tx.Receiver.User.User.ID, Refund: true, Source: stars.SourceLedger}, true
	}
	if tx.Source == nil || tx.Source.User == nil {
		return stars.Charge{}, false
	}
	source := tx.Source.User
	if source.TransactionType != stars.TxInvoicePayment || source.User.ID <= 0 {
		return stars.Charge{}, false
	}
	return stars.Charge{
		ID: tx.ID, Payer: source.User.ID, Payload: source.InvoicePayload,
		Currency: stars.Currency, Amount: tx.Amount, Fractional: tx.NanostarAmount != 0,
		SubscriptionPeriod: time.Duration(source.SubscriptionPeriod) * time.Second, Source: stars.SourceLedger,
	}, true
}
