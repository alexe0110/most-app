package stickerbot

import "time"

// The Pro offer: one purchase for a fixed period, not a subscription, so there
// is nothing to cancel or renew behind the user's back. Change the price here.
const (
	ProPrice   = 99 // Telegram Stars
	ProPeriod  = 30 * 24 * time.Hour
	ProPayload = "pro30"
	// StarsCurrency is the only currency Telegram allows for digital goods.
	StarsCurrency = "XTR"
)

// Free plan: mosaics made within FreeWindow, deleted ones included.
const (
	FreeMosaics = 3
	FreeWindow  = 30 * 24 * time.Hour
)

// Payment is a Stars payment for Pro.
type Payment struct {
	User       UserID // empty once the user is purged
	TgUserID   int64
	ChargeID   string // telegram_payment_charge_id
	Payload    string
	Currency   string // checked, not stored
	Amount     int
	RefundedAt time.Time
}

// CheckOrder validates an invoice before Telegram charges the user (the
// pre-checkout query) and again when the payment arrives.
func CheckOrder(payload, currency string, amount int) error {
	if payload != ProPayload || currency != StarsCurrency || amount != ProPrice {
		return ErrBadOrder
	}
	return nil
}
