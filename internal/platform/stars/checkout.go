package stars

import (
	"errors"
	"time"
)

// Checkout refusals, by the first check that failed. A bot maps any of them
// to its own "offer stale" answer.
var (
	ErrMalformed  = errors.New("stars: not a v1 order reference")
	ErrForeignBot = errors.New("stars: order of another bot")
	ErrNotPayer   = errors.New("stars: order issued to another payer")
	ErrExpired    = errors.New("stars: order expired")
	ErrNotOnSale  = errors.New("stars: product not on sale")
	ErrPrice      = errors.New("stars: wrong currency or amount")
)

// PreCheckout is a pre-checkout query: the invoice Telegram is about to charge
// and who pays it.
type PreCheckout struct {
	Payload, Currency string
	Amount            int
	Payer             int64 // the query's sender; 0 if Telegram sent none
}

// Catalog is what a bot sells now: its order code and the price in Stars of
// each product on sale.
type Catalog struct {
	Bot    string
	Prices map[string]int
}

// Check validates an invoice before Telegram charges the payer: a v1 reference
// of this bot, issued to this payer, not expired at now, for a product on sale,
// in Stars at its exact price. Passing is no payment: settlement reads the
// charge Telegram actually made.
func (c Catalog) Check(q PreCheckout, now time.Time) (OrderRef, error) {
	ref, ok := ParseOrderRef(q.Payload)
	switch {
	case !ok:
		return OrderRef{}, ErrMalformed
	case ref.Bot != c.Bot:
		return OrderRef{}, ErrForeignBot
	case ref.Payer != q.Payer:
		return OrderRef{}, ErrNotPayer
	case !now.Before(ref.Expires):
		return OrderRef{}, ErrExpired
	}
	price, onSale := c.Prices[ref.Product]
	switch {
	case !onSale:
		return OrderRef{}, ErrNotOnSale
	case q.Currency != Currency || q.Amount != price:
		return OrderRef{}, ErrPrice
	}
	return ref, nil
}
