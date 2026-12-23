package stickerbot

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/alexe0110/most-app/internal/platform/stars"
)

// The Pro offer: one purchase for a fixed period, not a subscription, so there
// is nothing to cancel or renew behind the user's back. An offer once sold never
// changes: a new price or period is a new product, and offerOf keeps the old one
// with its own terms, so its charges still settle as they were paid.
const (
	ProProduct = "pro30"
	ProPrice   = 99 // Telegram Stars
	ProPeriod  = 30 * 24 * time.Hour
)

// OfferTTL is how long an invoice can be paid. After it checkout calls the
// invoice stale and /pro issues a new one.
const OfferTTL = 24 * time.Hour

// Free plan: mosaics made within FreeWindow, deleted ones included, the ones
// Pro or a purchase paid for not.
const (
	FreeMosaics = 3
	FreeWindow  = 30 * 24 * time.Hour
)

// Offer is a product on its terms: the price and the Pro period it buys.
type Offer struct {
	Product string
	Price   int
	Period  time.Duration
}

// ProOffer is the offer /pro sells now.
func ProOffer() Offer { return Offer{Product: ProProduct, Price: ProPrice, Period: ProPeriod} }

// offerOf finds a product among every one ever sold, on its historical terms.
func offerOf(product string) (Offer, bool) {
	switch product {
	case ProProduct:
		return ProOffer(), true
	default:
		return Offer{}, false
	}
}

// InvoicePayload is the order reference of an invoice for the current offer
// issued to payer at now: the charge says what it bought and for whom, and
// checkout refuses it once OfferTTL is over.
func InvoicePayload(payer int64, now time.Time) string {
	return stars.OrderRef{Bot: BotName, Product: ProProduct, Payer: payer, Expires: now.Add(OfferTTL)}.String()
}

// catalog is what checkout accepts: the current offer only.
func catalog() stars.Catalog {
	return stars.Catalog{Bot: BotName, Prices: map[string]int{ProProduct: ProPrice}}
}

// parsePayload reads an invoice payload: the offer and the payer it is bound
// to. An order reference (stars.OrderRef) must be this bot's, of an offer ever
// sold; its expiry is not checked, since the Stars are already taken. The
// legacy forms settle as before: "pro30:<payer>", and "pro30" with payer 0,
// issued before invoices were bound. ok is false for anything else: another
// bot's reference, an unknown product, a bad payer, extra parts.
func parsePayload(payload string) (offer Offer, payer int64, ok bool) {
	if ref, isRef := stars.ParseOrderRef(payload); isRef {
		offer, ok = offerOf(ref.Product)
		if ref.Bot != BotName || !ok {
			return Offer{}, 0, false
		}
		return offer, ref.Payer, true
	}
	return parseLegacyPayload(payload)
}

// parseLegacyPayload reads the payloads of invoices issued before order
// references: "pro30" and "pro30:<payer>".
func parseLegacyPayload(payload string) (offer Offer, payer int64, ok bool) {
	product, id, bound := strings.Cut(payload, ":")
	offer, ok = offerOf(product)
	if !ok || !bound {
		return offer, 0, ok
	}
	payer, err := strconv.ParseInt(id, 10, 64)
	if err != nil || payer <= 0 {
		return Offer{}, 0, false
	}
	return offer, payer, true
}

// PaymentIssue is why a settled charge granted nothing and waits for support.
type PaymentIssue string

// Payment issues; "" is none.
const (
	// IssueUnknownOffer: the charge matches no offer ever sold.
	IssueUnknownOffer PaymentIssue = "unknown_offer"
	// IssuePayerMismatch: the invoice was bound to another user than the payer.
	IssuePayerMismatch PaymentIssue = "payer_mismatch"
	// IssueNoProfile: the payer had no profile to grant Pro to.
	IssueNoProfile PaymentIssue = "no_profile"
)

// Grant is the Pro period one charge bought.
type Grant struct {
	Start, End time.Time
}

// IsZero reports that the charge bought no period.
func (g Grant) IsZero() bool { return g.Start.IsZero() && g.End.IsZero() }

// Retract cuts the grant of a charge refunded at at. The refunded charge
// loses only its unused rest: its grant ends at at, kept within the grant, and
// a grant not yet started loses all of it. Grants stacked after it move back
// by shift, so each later purchase keeps its full period. A grant used up
// before the refund (January's, refunded in March) changes nothing. A charge
// without a recorded grant (a legacy row, a support case, a refund marker)
// changes nothing either: legacy history is ambiguous, so existing access is
// kept.
func Retract(g Grant, at time.Time) (end time.Time, shift time.Duration) {
	if g.IsZero() {
		return time.Time{}, 0
	}
	cut := at
	if cut.Before(g.Start) {
		cut = g.Start
	}
	if cut.After(g.End) {
		cut = g.End
	}
	return cut, g.End.Sub(cut)
}

// Payment is a Stars charge as the bot records it.
type Payment struct {
	// User is the profile the charge is linked to; empty once the user is
	// purged, for a payer without a profile at replay, or for a refund marker.
	User     UserID
	TgUserID int64
	ChargeID string // telegram_payment_charge_id
	Payload  string
	// Currency is checked, not stored: Telegram charges digital goods in Stars only.
	Currency string
	Amount   int // as charged
	// Product is the offer the charge settled for; empty if it matched none
	// or was recorded before offers were stored.
	Product string
	Grant   Grant // zero if the charge granted no Pro
	// Units is how many mosaics the charge bought; 0 if none. A charge buys
	// mosaics or a Pro period, never both.
	Units      int
	Issue      PaymentIssue // "" unless the charge waits for support
	RefundedAt time.Time
}

// Settlement is what recording a charge did.
type Settlement struct {
	Payment Payment // as recorded
	// ProUntil is the end of Pro of the user the charge is linked to; zero
	// when the charge is unlinked or granted nothing, never a date to show.
	ProUntil time.Time
	Added    bool // false: the charge was recorded before and nothing changed
}

// Refund is what recording a refund did.
type Refund struct {
	Payment Payment // as recorded after the refund
	// ProUntil is the end of Pro of the user the charge is linked to, after
	// the refund; zero when the charge is unlinked or Pro has ended.
	ProUntil time.Time
}

// Checkout is a pre-checkout query: an invoice about to be charged and who
// pays it.
type Checkout struct {
	Payload, Currency string
	Amount            int
	Payer             int64
}

// checkCheckout validates an invoice before Telegram charges the user: only
// an order reference of this bot for the current offer, issued to this payer,
// not expired at now, at its exact price. A legacy invoice is stale: /pro
// issues a new one.
func checkCheckout(c Checkout, now time.Time) error {
	_, err := catalog().Check(stars.PreCheckout{
		Payload: c.Payload, Currency: c.Currency, Amount: c.Amount, Payer: c.Payer,
	}, now)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrBadOrder, err)
	}
	return nil
}

// settle decides what a charge Telegram has already taken buys: its own
// offer, ever sold, on that offer's terms, or the issue it waits on support
// for. An expired offer still settles; a legacy unbound invoice settles for
// whoever paid it.
func settle(p Payment) (Offer, PaymentIssue) {
	offer, payer, ok := parsePayload(p.Payload)
	if !ok || p.Currency != stars.Currency || p.Amount != offer.Price {
		return Offer{}, IssueUnknownOffer
	}
	if payer != 0 && payer != p.TgUserID {
		return offer, IssuePayerMismatch
	}
	return offer, ""
}
