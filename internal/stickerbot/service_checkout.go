package stickerbot

import (
	"context"
	"fmt"
)

// InvoicePayload is the order reference of a Pro invoice issued to payer now,
// on the clock Checkout later checks its expiry with.
func (s *Service) InvoicePayload(payer int64) string { return InvoicePayload(payer, s.now()) }

// Checkout answers a pre-checkout query: the invoice must be the current offer
// issued to this payer and not yet expired (ErrBadOrder otherwise), and the
// storage must take queries now. Passing is not a settlement: it only says the
// bot can record the charge now; CompletePayment settles what Telegram
// actually charged.
func (s *Service) Checkout(ctx context.Context, c Checkout) error {
	if err := checkCheckout(c, s.now()); err != nil {
		return err
	}
	if err := s.repo.Ready(ctx); err != nil {
		return fmt.Errorf("storage not ready: %w", err)
	}
	return nil
}
