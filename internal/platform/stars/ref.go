package stars

import (
	"strconv"
	"strings"
	"time"
)

// Currency is the only currency Telegram allows for digital goods: Stars.
const Currency = "XTR"

// MaxPayloadBytes is Telegram's limit on an invoice payload.
const MaxPayloadBytes = 128

// refV1 opens every v1 order reference. A later format gets its own prefix,
// so invoices already issued keep parsing.
const refV1 = "m1"

// maxCodeLen bounds a bot or product code, so a v1 reference always fits
// within MaxPayloadBytes.
const maxCodeLen = 32

// OrderRef is a v1 order reference, the payload of an invoice: which bot sold
// what to whom, and until when the offer can be paid. It is formatted
// m1:<bot>:<product>:<payer>:<unix expiry>.
type OrderRef struct {
	Bot     string // the bot's order code: a-z, 0-9, _, up to 32 bytes
	Product string // the bot's product code, same alphabet
	Payer   int64  // the Telegram user the invoice is issued to
	// Expires is when the offer goes stale: checkout refuses it from then on.
	// It is kept to the second.
	Expires time.Time
}

// String formats the reference as an invoice payload. ParseOrderRef reads
// back only a Valid one.
func (r OrderRef) String() string {
	return strings.Join([]string{
		refV1, r.Bot, r.Product, strconv.FormatInt(r.Payer, 10), strconv.FormatInt(r.Expires.Unix(), 10),
	}, ":")
}

// Valid reports that every part is in range: both codes in the alphabet, a
// payer and an expiry after the Unix epoch.
func (r OrderRef) Valid() bool {
	return validCode(r.Bot) && validCode(r.Product) && r.Payer > 0 && r.Expires.Unix() > 0
}

// ParseOrderRef reads a v1 order reference. ok is false for anything else: a
// legacy or foreign payload, a part out of range, a missing or extra part.
func ParseOrderRef(payload string) (OrderRef, bool) {
	if len(payload) > MaxPayloadBytes {
		return OrderRef{}, false
	}
	parts := strings.Split(payload, ":")
	if len(parts) != 5 || parts[0] != refV1 {
		return OrderRef{}, false
	}
	payer, okPayer := parsePositive(parts[3])
	expires, okExpires := parsePositive(parts[4])
	ref := OrderRef{Bot: parts[1], Product: parts[2], Payer: payer, Expires: time.Unix(expires, 0).UTC()}
	if !okPayer || !okExpires || !ref.Valid() {
		return OrderRef{}, false
	}
	return ref, true
}

// parsePositive reads a number above zero in its one spelling, without a sign
// or leading zeros, so a reference has exactly one form.
func parsePositive(s string) (int64, bool) {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 || strconv.FormatInt(n, 10) != s {
		return 0, false
	}
	return n, true
}

func validCode(s string) bool {
	if s == "" || len(s) > maxCodeLen {
		return false
	}
	for _, c := range []byte(s) {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' {
			return false
		}
	}
	return true
}
