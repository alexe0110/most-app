package stickerbot

// MaxImageJobs exposes the image slot count to the external test package.
const MaxImageJobs = maxImageJobs

// Settle exposes settlement to the external test package.
func Settle(p Payment) (Offer, PaymentIssue) { return settle(p) }
