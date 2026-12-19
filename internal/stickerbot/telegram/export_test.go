package telegram

import "time"

// CheckoutTimeout exposes the bound of the checks before a payment is charged.
const CheckoutTimeout = checkoutTimeout

// Backoff exposes the wait of Watch after a failed pass.
func Backoff(s Schedule, prev time.Duration) time.Duration { return s.backoff(prev) }
