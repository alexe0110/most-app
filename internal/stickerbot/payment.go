package stickerbot

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/alexe0110/most-app/internal/platform/stars"
)

// The Pro offer: one purchase for a fixed period, not a subscription, so there
// is nothing to cancel or renew behind the user's back.
const (
	ProProduct = "pro30"
	ProPrice   = 99 // Telegram Stars
	ProPeriod  = 30 * 24 * time.Hour
)

// The offers of mosaics by the piece: one, and a pack that costs less apiece.
const (
	MosaicProduct     = "mosaic1"
	MosaicPrice       = 15
	MosaicPackProduct = "mosaic5"
	MosaicPackPrice   = 49
	MosaicPackUnits   = 5
)

// OfferTTL is how long an invoice can be paid. After it checkout calls the
// invoice stale and the user asks for a new one.
const OfferTTL = 24 * time.Hour

// Free plan: mosaics made within FreeWindow, deleted ones included, the ones
// Pro or a purchase paid for not.
const (
	FreeMosaics = 3
	FreeWindow  = 30 * 24 * time.Hour
)

// Offer is a product on its terms: the price and what it buys, a Pro period or
// Units mosaics, never both. An offer once sold never changes: other terms are a
// new product.
type Offer struct {
	Product string
	Price   int
	Period  time.Duration
	Units   int
}

// ProOffer is the Pro period on sale.
func ProOffer() Offer { return Offer{Product: ProProduct, Price: ProPrice, Period: ProPeriod} }

// mosaicOffers are the mosaics by the piece, the smallest purchase first.
func mosaicOffers() []Offer {
	return []Offer{
		{Product: MosaicProduct, Price: MosaicPrice, Units: 1},
		{Product: MosaicPackProduct, Price: MosaicPackPrice, Units: MosaicPackUnits},
	}
}

// offersOnSale are the offers an invoice is issued and charged for now. Mosaics
// are sold only behind their switch.
func offersOnSale(mosaics bool) []Offer {
	if !mosaics {
		return []Offer{ProOffer()}
	}
	return append(mosaicOffers(), ProOffer())
}

// offersEverSold are the offers a charge settles for, whatever is on sale now. An
// offer that leaves offersOnSale stays here on its own terms, so its charges
// still settle as they were paid.
func offersEverSold() []Offer { return append(mosaicOffers(), ProOffer()) }

func findOffer(offers []Offer, product string) (Offer, bool) {
	i := slices.IndexFunc(offers, func(o Offer) bool { return o.Product == product })
	if i < 0 {
		return Offer{}, false
	}
	return offers[i], true
}

// Order is a purchase to invoice: the offer and the payload its charge will
// carry.
type Order struct {
	Offer   Offer
	Payload string
}

// InvoicePayload is the order reference of an invoice for product issued to
// payer at now: the charge says what it bought and for whom, and checkout
// refuses it once OfferTTL is over.
func InvoicePayload(product string, payer int64, now time.Time) string {
	return stars.OrderRef{Bot: BotName, Product: product, Payer: payer, Expires: now.Add(OfferTTL)}.String()
}

// parsePayload reads an invoice payload: the offer and the payer it is bound
// to. An order reference (stars.OrderRef) must be this bot's, of an offer ever
// sold; its expiry is not checked, since the Stars are already taken. The
// legacy forms settle as before: "pro30:<payer>", and "pro30" with payer 0,
// issued before invoices were bound. ok is false for anything else: another
// bot's reference, an unknown product, a bad payer, extra parts.
func parsePayload(payload string) (offer Offer, payer int64, ok bool) {
	if ref, isRef := stars.ParseOrderRef(payload); isRef {
		offer, ok = findOffer(offersEverSold(), ref.Product)
		if ref.Bot != BotName || !ok {
			return Offer{}, 0, false
		}
		return offer, ref.Payer, true
	}
	return parseLegacyPayload(payload)
}

// parseLegacyPayload reads the payloads of invoices issued before order
// references, when only Pro was sold: "pro30" and "pro30:<payer>".
func parseLegacyPayload(payload string) (offer Offer, payer int64, ok bool) {
	product, id, bound := strings.Cut(payload, ":")
	if product != ProProduct {
		return Offer{}, 0, false
	}
	if !bound {
		return ProOffer(), 0, true
	}
	payer, err := strconv.ParseInt(id, 10, 64)
	if err != nil || payer <= 0 {
		return Offer{}, 0, false
	}
	return ProOffer(), payer, true
}

// PaymentIssue is why a settled charge granted nothing and waits for support.
type PaymentIssue string

// Payment issues; "" is none.
const (
	// IssueUnknownOffer: the charge matches no offer ever sold.
	IssueUnknownOffer PaymentIssue = "unknown_offer"
	// IssuePayerMismatch: the invoice was bound to another user than the payer.
	IssuePayerMismatch PaymentIssue = "payer_mismatch"
	// IssueNoProfile: the payer had no profile to give the purchase to.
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

// HasMosaics reports that the charge gave mosaics to a user who still has their
// profile: a deletion of data unlinks the charge and takes them away.
func (p Payment) HasMosaics() bool { return p.Units > 0 && p.User != "" }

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
	// Used is how many mosaics the charge made: they stay the user's. Pending is
	// how many attempts are unsettled at the moment: those that are made stay too.
	Used, Pending int
}

// TakenBack is how many mosaics of the charge the user can no longer make.
func (r Refund) TakenBack() int { return r.Payment.Units - r.Used - r.Pending }

// Checkout is a pre-checkout query: an invoice about to be charged and who
// pays it.
type Checkout struct {
	Payload, Currency string
	Amount            int
	Payer             int64
}

// checkCheckout validates an invoice before Telegram charges the user: only
// an order reference of this bot for one of the offers on sale, issued to this
// payer, not expired at now, at its exact price. A legacy invoice is stale: /pro
// issues a new one.
func checkCheckout(c Checkout, onSale []Offer, now time.Time) error {
	catalog := stars.Catalog{Bot: BotName, Prices: make(map[string]int, len(onSale))}
	for _, o := range onSale {
		catalog.Prices[o.Product] = o.Price
	}
	_, err := catalog.Check(stars.PreCheckout{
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
