package stickerbot

import (
	"time"

	"github.com/alexe0110/most-app/internal/platform/admission"
)

// MaxImageJobs exposes the image slot count to the external test package.
const MaxImageJobs = admission.DefaultSlots

// Settle exposes settlement to the external test package.
func Settle(p Payment) (Offer, PaymentIssue) { return settle(p) }

// CheckCheckout exposes the invoice check of a pre-checkout query.
func CheckCheckout(c Checkout, mosaics bool, now time.Time) error {
	return checkCheckout(c, offersOnSale(mosaics), now)
}
