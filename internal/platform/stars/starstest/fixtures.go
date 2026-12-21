package starstest

import (
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/stars"
)

// RetiredProduct is a product code no catalog sells any more: an old product.
// Checkout refuses a new order of it; whether a charge already taken for it
// settles is the bot's history.
const RetiredProduct = "retired"

// Now is the clock of the fixtures.
func Now() time.Time { return time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC) }

// Ref is a v1 order reference of a bot's product issued to payer, payable
// until expires.
func Ref(bot, product string, payer int64, expires time.Time) string {
	return stars.OrderRef{Bot: bot, Product: product, Payer: payer, Expires: expires}.String()
}

// StaleRef is an offer that went stale a second before now: checkout refuses
// it, though a charge already taken for it still settles.
func StaleRef(bot, product string, payer int64, now time.Time) string {
	return Ref(bot, product, payer, now.Add(-time.Second))
}

// TwoBots are the references two bots issue to the same payer for the same
// product code: they differ only in the bot, so neither bot accepts the
// other's, and each bot's charges have ids of their own.
func TwoBots(botA, botB, product string, payer int64, expires time.Time) (a, b string) {
	return Ref(botA, product, payer, expires), Ref(botB, product, payer, expires)
}

// Payment is a live successful_payment of a one-time invoice.
func Payment(charge, payload string, amount int) models.SuccessfulPayment {
	return models.SuccessfulPayment{
		Currency: stars.Currency, TotalAmount: amount, InvoicePayload: payload, TelegramPaymentChargeID: charge,
	}
}

// Duplicate is a payment as Telegram may deliver it: twice, the same charge.
func Duplicate(p models.SuccessfulPayment) []models.SuccessfulPayment {
	return []models.SuccessfulPayment{p, p}
}

// FirstRecurring is the first payment of a subscription, paid until expires.
func FirstRecurring(charge, payload string, amount int, expires time.Time) models.SuccessfulPayment {
	p := Renewal(charge, payload, amount, expires)
	p.IsFirstRecurring = true
	return p
}

// Renewal is a later payment of a subscription: Telegram's expiration date is
// the new end of access, whatever the old end was.
func Renewal(charge, payload string, amount int, expires time.Time) models.SuccessfulPayment {
	p := Payment(charge, payload, amount)
	p.IsRecurring = true
	p.SubscriptionExpirationDate = int(expires.Unix())
	return p
}

// CanceledWithAccess is a subscription canceled at now with left of its paid
// period still to run.
func CanceledWithAccess(now time.Time, left time.Duration) stars.Subscription {
	return stars.Subscription{ExpiresAt: now.Add(left), Canceled: true}
}
