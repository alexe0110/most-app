package stars

import "time"

// SubscriptionPeriod is the only period Telegram allows for a Stars
// subscription.
const SubscriptionPeriod = 30 * 24 * time.Hour

// TxInvoicePayment is the ledger's transaction type of a user's payment of an
// invoice and of its refund.
const TxInvoicePayment = "invoice_payment"

// Source is where the facts of a charge were read. The two carry different
// facts of the same charge.
type Source int

// Sources of charge facts; the zero value is none, and classifies as unknown.
const (
	// SourceUpdate is a live successful_payment: it says whether the charge
	// recurs and until when it pays.
	SourceUpdate Source = iota + 1
	// SourceLedger is a getStarTransactions row: it has a subscription's
	// period, but neither is_recurring nor the expiration date.
	SourceLedger
)

// Charge is what Telegram tells of one Stars charge, before a bot decides what
// it buys.
type Charge struct {
	// ID is telegram_payment_charge_id; the ledger rows of the charge and of
	// its refund carry the same id.
	ID      string
	Payer   int64
	Payload string // the invoice payload: an OrderRef since v1
	// Currency is as Telegram reports it; a ledger row has none, so the
	// transport fills in Currency.
	Currency string
	Amount   int // whole Stars
	// Fractional marks a ledger amount with a nanostar part, which no price in
	// whole Stars matches.
	Fractional bool
	// SubscriptionPeriod is a subscription charge's period as the ledger shows
	// it; 0 for a one-time charge and for every live update.
	SubscriptionPeriod time.Duration
	// ExpiresAt is subscription_expiration_date: the end of the period a
	// subscription charge paid for; zero when Telegram sent none.
	ExpiresAt time.Time
	// Recurring and FirstRecurring are is_recurring and is_first_recurring of
	// a live update.
	Recurring, FirstRecurring bool
	// Refund marks the ledger's refund of charge ID to Payer.
	Refund bool
	Source Source
}

// PaidUntil is the end of access a subscription charge paid for: Telegram's
// subscription_expiration_date, as is. ok is false when the charge carries
// none (a one-time charge, a ledger row): the end is then unknown, and is never
// guessed as the current end plus a period, which would stack an overlap.
func (c Charge) PaidUntil() (time.Time, bool) {
	if !c.Recurring || c.ExpiresAt.IsZero() {
		return time.Time{}, false
	}
	return c.ExpiresAt, true
}

// Kind is what a charge or a subscription state means to a bot.
type Kind string

// Kinds of payment events.
const (
	// KindInitial is a one-time purchase or the first payment of a subscription.
	KindInitial Kind = "initial"
	// KindRenewal is a later payment of a subscription.
	KindRenewal Kind = "renewal"
	// KindCancellation is a canceled subscription that still runs: access
	// stays until its paid period ends.
	KindCancellation Kind = "cancellation"
	// KindExpiration is a subscription whose paid period is over.
	KindExpiration Kind = "expiration"
	// KindRefund is the refund of a charge.
	KindRefund Kind = "refund"
	// KindUnknown means the facts do not tell: support decides.
	KindUnknown Kind = "unknown"
)

// Classify says what a charge is. A ledger subscription charge is unknown: the
// ledger has no is_recurring, so a first payment and a renewal look the same,
// and reconciliation hands it to support rather than guess. Telegram sends no
// payment for a cancellation or an expiration: those are Subscription.Event.
func Classify(c Charge) Kind {
	switch {
	case c.Refund:
		return KindRefund
	case c.ID == "" || c.Payer <= 0:
		return KindUnknown
	case c.Source == SourceLedger && c.SubscriptionPeriod == 0:
		return KindInitial
	case c.Source != SourceUpdate:
		return KindUnknown
	case c.Recurring && !c.FirstRecurring:
		return KindRenewal
	case c.FirstRecurring && !c.Recurring:
		return KindUnknown // the facts contradict each other
	default:
		return KindInitial
	}
}

// Subscription is a bot's record of a payer's subscription: the end of the
// paid period, from the last charge's PaidUntil, and whether its renewal is
// canceled. Telegram reports neither a cancellation nor an expiration: Canceled
// is what the bot set through editUserStarSubscription, and a renewal that has
// not come by ExpiresAt is an expiration.
type Subscription struct {
	ExpiresAt time.Time
	Canceled  bool
}

// Active reports access at now: until ExpiresAt, canceled or not.
func (s Subscription) Active(now time.Time) bool { return now.Before(s.ExpiresAt) }

// Event says what the subscription means at now: KindExpiration once the paid
// period is over, KindCancellation while a canceled one still runs, and
// KindUnknown without a known end. ok is false for a running subscription that
// renews: nothing happened.
func (s Subscription) Event(now time.Time) (Kind, bool) {
	switch {
	case s.ExpiresAt.IsZero():
		return KindUnknown, true
	case !s.Active(now):
		return KindExpiration, true
	case s.Canceled:
		return KindCancellation, true
	default:
		return "", false
	}
}
