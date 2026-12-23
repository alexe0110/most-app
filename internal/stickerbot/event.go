package stickerbot

import (
	"context"
	"time"
)

// EventName is the name of a product event.
type EventName string

// Product events: the steps to a purchase that no table shows. A mosaic made is
// a row of its attempt and a charge is a row of the payment, so neither is an
// event (docs/metrics.md).
const (
	EventMosaicOffered    EventName = "mosaic_offered"    // a picture's first mosaic preview
	EventFreeLimitHit     EventName = "free_limit_hit"    // nothing left to make a mosaic with: purchases are offered
	EventInvoiceSent      EventName = "invoice_sent"      // Telegram took the invoice
	EventCheckoutRejected EventName = "checkout_rejected" // an invoice refused before the charge
)

// InvoiceEntry tells which screen an invoice was asked for from.
type InvoiceEntry string

// Screens that offer a purchase.
const (
	EntryCommand InvoiceEntry = "command" // /pro
	EntryLimit   InvoiceEntry = "limit"   // the preview of a mosaic there is nothing left for
	EntryStart   InvoiceEntry = "start"   // /start pro, from a forwarded invoice
)

// RejectReason is why an invoice was refused before the charge.
type RejectReason string

// Reasons of a refusal.
const (
	RejectStaleOffer  RejectReason = "stale_offer" // expired, ended, not this payer's or not an offer at all
	RejectUnavailable RejectReason = "unavailable" // the bot could not record a charge at the moment
	RejectUnresolved  RejectReason = "unresolved"  // an earlier charge of the payer is not resolved
)

// EventProps are the details of an event, enumerated values only. Titles,
// captions, file ids and charge ids never belong here. Empty fields are omitted.
type EventProps struct {
	Entry   InvoiceEntry // invoice_sent; empty for a button that did not say
	Product string       // invoice_sent: the offer's
	Reason  RejectReason // checkout_rejected
}

// Event is one product event. An empty User is an anonymous event.
type Event struct {
	User  UserID
	Name  EventName
	Props EventProps
}

// eventTimeout bounds the write of an event, so a slow database holds the
// handler no longer than that.
const eventTimeout = 2 * time.Second

// Track records a product event. A failed write is logged and dropped: an event
// never breaks or changes what it describes.
func (s *Service) Track(ctx context.Context, e Event) {
	ctx, cancel := context.WithTimeout(ctx, eventTimeout)
	defer cancel()
	if err := s.repo.RecordEvent(ctx, e); err != nil {
		s.log.WarnContext(ctx, "record event", "event", string(e.Name), "user_id", string(e.User), "err", err)
	}
}
