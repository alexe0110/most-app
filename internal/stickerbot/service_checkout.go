package stickerbot

import (
	"context"
	"fmt"
)

// MosaicOffers are the offers of mosaics by the piece, the smallest purchase
// first; none while they are not on sale.
func (s *Service) MosaicOffers() []Offer {
	if !s.mosaicSales {
		return nil
	}
	return mosaicOffers()
}

// Order starts a purchase of product by payer, on the clock Checkout later
// checks its expiry with; ErrNotOnSale if the product is not sold now.
func (s *Service) Order(product string, payer int64) (Order, error) {
	offer, ok := findOffer(offersOnSale(s.mosaicSales), product)
	if !ok {
		return Order{}, ErrNotOnSale
	}
	return Order{Offer: offer, Payload: InvoicePayload(product, payer, s.now())}, nil
}

// CanBuy refuses payer another purchase while an earlier charge of theirs is
// unresolved, since they could pay twice for one thing: ErrChargeUnrecorded if one
// of missed, the charges the channel saw fail to record, has no record still, and
// ErrOpenCase if a recorded one waits for support. On any other error it is not
// known whether they can.
func (s *Service) CanBuy(ctx context.Context, payer int64, missed []string) error {
	if len(missed) > 0 {
		recorded, err := s.repo.Payments(ctx, missed)
		if err != nil {
			return fmt.Errorf("look up missed charges: %w", err)
		}
		if len(recorded) < len(missed) {
			return ErrChargeUnrecorded
		}
	}
	open, err := s.repo.HasOpenPaymentCase(ctx, payer)
	if err != nil {
		return fmt.Errorf("open payment case: %w", err)
	}
	if open {
		return ErrOpenCase
	}
	return nil
}

// Checkout answers a pre-checkout query: the invoice must be of an offer on sale,
// issued to this payer and not yet expired (ErrBadOrder otherwise), and the
// storage must take queries now. Passing is not a settlement: it only says the
// bot can record the charge now; CompletePayment settles what Telegram
// actually charged.
func (s *Service) Checkout(ctx context.Context, c Checkout) error {
	if err := checkCheckout(c, offersOnSale(s.mosaicSales), s.now()); err != nil {
		return err
	}
	if err := s.repo.Ready(ctx); err != nil {
		return fmt.Errorf("storage not ready: %w", err)
	}
	return nil
}
