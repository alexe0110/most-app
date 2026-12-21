package stickerbot_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/stars"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

func TestCheckCheckout(t *testing.T) {
	t.Parallel()
	now := clockStart
	bound := stickerbot.InvoicePayload(alice.TgID, now)
	ref := func(bot, product string, payer int64) string {
		return stars.OrderRef{Bot: bot, Product: product, Payer: payer, Expires: now.Add(time.Hour)}.String()
	}
	tests := []struct {
		name     string
		payload  string
		currency string
		amount   int
		cause    error // the protocol's refusal under ErrBadOrder; nil: passes
	}{
		{"current offer bound to the payer", bound, "XTR", stickerbot.ProPrice, nil},
		{"issued a second short of the offer's life", stickerbot.InvoicePayload(alice.TgID, now.Add(time.Second-stickerbot.OfferTTL)), "XTR", stickerbot.ProPrice, nil},
		{"expired offer", stickerbot.InvoicePayload(alice.TgID, now.Add(-stickerbot.OfferTTL)), "XTR", stickerbot.ProPrice, stars.ErrExpired},
		{"legacy unbound invoice", stickerbot.ProProduct, "XTR", stickerbot.ProPrice, stars.ErrMalformed},
		{"legacy bound invoice", "pro30:101", "XTR", stickerbot.ProPrice, stars.ErrMalformed},
		{"another payer's invoice", stickerbot.InvoicePayload(alice.TgID+1, now), "XTR", stickerbot.ProPrice, stars.ErrNotPayer},
		{"another bot's offer for the same payer and product", ref("tools", stickerbot.ProProduct, alice.TgID), "XTR", stickerbot.ProPrice, stars.ErrForeignBot},
		{"wrong currency", bound, "USD", stickerbot.ProPrice, stars.ErrPrice},
		{"wrong amount", bound, "XTR", 1, stars.ErrPrice},
		{"unknown product", ref(stickerbot.OrderBot, "pro60", alice.TgID), "XTR", stickerbot.ProPrice, stars.ErrNotOnSale},
		{"legacy unknown product", "pro60:101", "XTR", stickerbot.ProPrice, stars.ErrMalformed},
		{"payer is not a number", "pro30:abc", "XTR", stickerbot.ProPrice, stars.ErrMalformed},
		{"extra part", bound + ":1", "XTR", stickerbot.ProPrice, stars.ErrMalformed},
		{"empty", "", "XTR", stickerbot.ProPrice, stars.ErrMalformed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := stickerbot.CheckCheckout(stickerbot.Checkout{
				Payload: tt.payload, Currency: tt.currency, Amount: tt.amount, Payer: alice.TgID,
			}, now)
			if tt.cause == nil {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, stickerbot.ErrBadOrder)
			require.ErrorIs(t, err, tt.cause)
		})
	}
}

func TestSettle(t *testing.T) {
	t.Parallel()
	pro := stickerbot.ProOffer()
	charge := func(payload, currency string, amount int) stickerbot.Payment {
		return stickerbot.Payment{TgUserID: alice.TgID, Payload: payload, Currency: currency, Amount: amount}
	}
	bound := stickerbot.InvoicePayload(alice.TgID, clockStart)
	ref := func(bot, product string) string {
		return stars.OrderRef{Bot: bot, Product: product, Payer: alice.TgID, Expires: clockStart}.String()
	}
	tests := []struct {
		name   string
		charge stickerbot.Payment
		offer  stickerbot.Offer
		issue  stickerbot.PaymentIssue
	}{
		{"legacy unbound pro30 on its own terms", charge("pro30", "XTR", 99), pro, ""},
		{"legacy bound to the payer", charge("pro30:101", "XTR", 99), pro, ""},
		{"legacy bound to another payer", charge("pro30:102", "XTR", 99), pro, stickerbot.IssuePayerMismatch},
		{"bound to the payer", charge(bound, "XTR", 99), pro, ""},
		{"offer expired before the charge: the Stars are taken", charge(stickerbot.InvoicePayload(alice.TgID, clockStart.Add(-48*time.Hour)), "XTR", 99), pro, ""},
		{"bound to another payer", charge(stickerbot.InvoicePayload(alice.TgID+1, clockStart), "XTR", 99), pro, stickerbot.IssuePayerMismatch},
		{"another bot's reference", charge(ref("tools", stickerbot.ProProduct), "XTR", 99), stickerbot.Offer{}, stickerbot.IssueUnknownOffer},
		{"reference to an unknown product", charge(ref(stickerbot.OrderBot, "pro60"), "XTR", 99), stickerbot.Offer{}, stickerbot.IssueUnknownOffer},
		{"amount off the offer", charge(bound, "XTR", 149), stickerbot.Offer{}, stickerbot.IssueUnknownOffer},
		{"not a plain Stars charge", charge(bound, "", 99), stickerbot.Offer{}, stickerbot.IssueUnknownOffer},
		{"unknown product", charge("pro60:101", "XTR", 99), stickerbot.Offer{}, stickerbot.IssueUnknownOffer},
		{"malformed payload", charge("pro30:", "XTR", 99), stickerbot.Offer{}, stickerbot.IssueUnknownOffer},
		{"malformed reference", charge("m1:stickers:pro30:abc:1", "XTR", 99), stickerbot.Offer{}, stickerbot.IssueUnknownOffer},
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
