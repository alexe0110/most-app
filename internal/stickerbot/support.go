package stickerbot

import "time"

// FeedbackRetention is how long the links of support requests are kept: the
// half year of Most Files (platform/jobs retention), the one the privacy policy
// promises. A copy, since the domain may not import platform/jobs. Each new
// request deletes the links past it.
const FeedbackRetention = 180 * 24 * time.Hour

// EventRetention is how long product events are kept, the same half year.
const EventRetention = FeedbackRetention

// MaxReceipts is how many of the user's newest payments payment support offers
// to pick from.
const MaxReceipts = 5

// FeedbackRecord is what one support request left in the support chat: the
// header and the copies, all leading back to the user.
type FeedbackRecord struct {
	User       UserID
	ChatID     int64
	MessageIDs []int
}

// Receipt is one of the user's own charges as payment support shows it: what
// it bought, for how much, when, and where it stands. It carries neither the
// payload nor the payer.
type Receipt struct {
	ChargeID string
	// Product is the offer the charge settled for; empty if it matched none or
	// was recorded before offers were stored.
	Product string
	Amount  int
	// PaidAt is when the bot recorded the charge: at the payment, or a little
	// later when reconciliation found it.
	PaidAt     time.Time
	Grant      Grant        // zero if the charge granted no Pro
	Units      int          // mosaics it bought; 0 if none
	Used       int          // of them made
	Pending    int          // of them unsettled yet
	Issue      PaymentIssue // "" unless the charge waits for support
	RefundedAt time.Time
}
