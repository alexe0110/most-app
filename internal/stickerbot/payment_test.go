package stickerbot_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

func TestCheckCheckout(t *testing.T) {
	t.Parallel()
	bound := stickerbot.InvoicePayload(alice.TgID)
	tests := []struct {
		name     string
		payload  string
		currency string
		amount   int
		ok       bool
	}{
		{"current offer bound to the payer", bound, "XTR", stickerbot.ProPrice, true},
		{"legacy unbound invoice", stickerbot.ProProduct, "XTR", stickerbot.ProPrice, false},
		{"another payer's invoice", stickerbot.InvoicePayload(alice.TgID + 1), "XTR", stickerbot.ProPrice, false},
		{"wrong currency", bound, "USD", stickerbot.ProPrice, false},
		{"wrong amount", bound, "XTR", 1, false},
		{"unknown product", "pro60:101", "XTR", stickerbot.ProPrice, false},
		{"payer is not a number", "pro30:abc", "XTR", stickerbot.ProPrice, false},
		{"extra part", bound + ":1", "XTR", stickerbot.ProPrice, false},
		{"empty", "", "XTR", stickerbot.ProPrice, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := stickerbot.CheckCheckout(stickerbot.Checkout{
				Payload: tt.payload, Currency: tt.currency, Amount: tt.amount, Payer: alice.TgID,
			})
			if tt.ok {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, stickerbot.ErrBadOrder)
			}
		})
	}
}

func TestSettle(t *testing.T) {
	t.Parallel()
	pro := stickerbot.ProOffer()
	charge := func(payload, currency string, amount int) stickerbot.Payment {
		return stickerbot.Payment{TgUserID: alice.TgID, Payload: payload, Currency: currency, Amount: amount}
	}
	tests := []struct {
		name   string
		charge stickerbot.Payment
		offer  stickerbot.Offer
		issue  stickerbot.PaymentIssue
	}{
		{"legacy unbound pro30 on its own terms", charge("pro30", "XTR", 99), pro, ""},
		{"bound to the payer", charge(stickerbot.InvoicePayload(alice.TgID), "XTR", 99), pro, ""},
		{"bound to another payer", charge(stickerbot.InvoicePayload(alice.TgID+1), "XTR", 99), pro, stickerbot.IssuePayerMismatch},
		{"amount off the offer", charge(stickerbot.InvoicePayload(alice.TgID), "XTR", 149), stickerbot.Offer{}, stickerbot.IssueUnknownOffer},
		{"not a plain Stars charge", charge(stickerbot.InvoicePayload(alice.TgID), "", 99), stickerbot.Offer{}, stickerbot.IssueUnknownOffer},
		{"unknown product", charge("pro60:101", "XTR", 99), stickerbot.Offer{}, stickerbot.IssueUnknownOffer},
		{"malformed payload", charge("pro30:", "XTR", 99), stickerbot.Offer{}, stickerbot.IssueUnknownOffer},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			offer, issue := stickerbot.Settle(tt.charge)
			require.Equal(t, tt.offer, offer)
			require.Equal(t, tt.issue, issue)
		})
	}
}

func TestRetract(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	g := stickerbot.Grant{Start: start, End: start.Add(stickerbot.ProPeriod)}
	tests := []struct {
		name  string
		grant stickerbot.Grant
		at    time.Time
		end   time.Time
		shift time.Duration
	}{
		{"not started: all of it", g, start.Add(-day), start, stickerbot.ProPeriod},
		{"running: the unused rest", g, start.Add(10 * day), start.Add(10 * day), 20 * day},
		{"used up: nothing", g, g.End.Add(day), g.End, 0},
		{"no grant: nothing", stickerbot.Grant{}, start, time.Time{}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			end, shift := stickerbot.Retract(tt.grant, tt.at)
			require.Equal(t, tt.end, end)
			require.Equal(t, tt.shift, shift)
		})
	}
}
