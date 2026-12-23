package telegram

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// missedChargeTTL is far beyond what reconciliation needs to record a charge once
// the database is back; one it can never record must not stop the sales to the
// payer forever.
const missedChargeTTL = 24 * time.Hour

// missedCharges are the payments the bot was told about and failed to record, by
// charge id: the Telegram id of who paid. Losing them in a restart is harmless:
// the bot does not start until reconciliation has recorded every charge of
// Telegram's ledger. One that the process it replaces fails to record after that
// is not known here until the next pass, minutes later. Deleting the user's data
// leaves them, as it leaves the recorded payments: the Stars are taken all the same.
type missedCharges struct{ payers *tg.TTLMap[string, int64] }

func newMissedCharges(now func() time.Time) missedCharges {
	return missedCharges{tg.NewTTLMap[string, int64](missedChargeTTL, tg.MaxStoreEntries, now)}
}

func (m missedCharges) add(charge string, payer int64) { m.payers.Set(charge, payer) }

// of lists the payer's.
func (m missedCharges) of(payer int64) []string {
	var charges []string
	m.payers.DeleteFunc(func(charge string, by int64) bool { // only a look: the map has no other way to list its entries
		if by == payer {
			charges = append(charges, charge)
		}
		return false
	})
	return slices.DeleteFunc(charges, func(charge string) bool { // that look sees the expired too
		_, live := m.payers.Get(charge)
		return !live
	})
}

func (m missedCharges) forget(charges []string) {
	for _, c := range charges {
		m.payers.Delete(c)
	}
}

// purchaseBlock tells why payer must not pay now: an earlier charge of theirs is
// unresolved, and another payment could take the Stars twice for one thing. ""
// lets them buy.
func (h *handlers) purchaseBlock(ctx context.Context, payer int64) (string, error) {
	missed := h.missed.of(payer)
	err := h.Svc.CanBuy(ctx, payer, missed)
	switch {
	case errors.Is(err, stickerbot.ErrChargeUnrecorded):
		return textBuyUnrecorded, nil
	case err != nil && !errors.Is(err, stickerbot.ErrOpenCase):
		return "", err
	}
	// Each of them has a record now, whoever made it: a repeated update,
	// reconciliation, a refund or another process.
	h.missed.forget(missed)
	if err != nil {
		return textBuyOpenCase, nil
	}
	return "", nil
}

// purchaseNote is purchaseBlock for a screen that sells: with a note it has no
// purchase buttons. A failed check leaves them, since onBuy checks again.
func (h *handlers) purchaseNote(ctx context.Context, payer int64) string {
	note, err := h.purchaseBlock(ctx, payer)
	if err != nil {
		h.logFailure(ctx, "check for an unresolved charge", err)
	}
	return note
}
