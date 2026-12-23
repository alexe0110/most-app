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
	bound := stickerbot.InvoicePayload(stickerbot.ProProduct, alice.TgID, now)
	ref := func(bot, product string, payer int64) string {
		return stars.OrderRef{Bot: bot, Product: product, Payer: payer, Expires: now.Add(time.Hour)}.String()
	}
	one := stickerbot.InvoicePayload(stickerbot.MosaicProduct, alice.TgID, now)
	five := stickerbot.InvoicePayload(stickerbot.MosaicPackProduct, alice.TgID, now)
	tests := []struct {
		name     string
		payload  string
		currency string
		amount   int
		cause    error // the protocol's refusal under ErrBadOrder; nil: passes
	}{
		{"current offer bound to the payer", bound, "XTR", stickerbot.ProPrice, nil},
		{"issued a second short of the offer's life", stickerbot.InvoicePayload(stickerbot.ProProduct, alice.TgID, now.Add(time.Second-stickerbot.OfferTTL)), "XTR", stickerbot.ProPrice, nil},
		{"expired offer", stickerbot.InvoicePayload(stickerbot.ProProduct, alice.TgID, now.Add(-stickerbot.OfferTTL)), "XTR", stickerbot.ProPrice, stars.ErrExpired},
		{"legacy unbound invoice", stickerbot.ProProduct, "XTR", stickerbot.ProPrice, stars.ErrMalformed},
		{"legacy bound invoice", "pro30:101", "XTR", stickerbot.ProPrice, stars.ErrMalformed},
		{"another payer's invoice", stickerbot.InvoicePayload(stickerbot.ProProduct, alice.TgID+1, now), "XTR", stickerbot.ProPrice, stars.ErrNotPayer},
		{"another bot's offer for the same payer and product", ref("tools", stickerbot.ProProduct, alice.TgID), "XTR", stickerbot.ProPrice, stars.ErrForeignBot},
		{"wrong currency", bound, "USD", stickerbot.ProPrice, stars.ErrPrice},
		{"wrong amount", bound, "XTR", 1, stars.ErrPrice},
		{"unknown product", ref(stickerbot.BotName, "pro60", alice.TgID), "XTR", stickerbot.ProPrice, stars.ErrNotOnSale},
		{"legacy unknown product", "pro60:101", "XTR", stickerbot.ProPrice, stars.ErrMalformed},
		{"payer is not a number", "pro30:abc", "XTR", stickerbot.ProPrice, stars.ErrMalformed},
		{"extra part", bound + ":1", "XTR", stickerbot.ProPrice, stars.ErrMalformed},
		{"empty", "", "XTR", stickerbot.ProPrice, stars.ErrMalformed},
		{"one mosaic", one, "XTR", 15, nil},
		{"five mosaics", five, "XTR", 49, nil},
		{"five mosaics at the price of one", five, "XTR", 15, stars.ErrPrice},
		{"mosaics never had a legacy form", "mosaic1:101", "XTR", 15, stars.ErrMalformed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			for _, sales := range []bool{true, false} {
				cause := tt.cause
				if !sales && (tt.payload == one || tt.payload == five) {
					cause = stars.ErrNotOnSale // the rest does not depend on the switch
				}
				err := stickerbot.CheckCheckout(stickerbot.Checkout{
					Payload: tt.payload, Currency: tt.currency, Amount: tt.amount, Payer: alice.TgID,
				}, sales, now)
				if cause == nil {
					require.NoError(t, err, sales)
					continue
				}
				require.ErrorIs(t, err, stickerbot.ErrBadOrder, sales)
				require.ErrorIs(t, err, cause, sales)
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
	bound := stickerbot.InvoicePayload(stickerbot.ProProduct, alice.TgID, clockStart)
	one := stickerbot.Offer{Product: "mosaic1", Price: 15, Units: 1}
	five := stickerbot.Offer{Product: "mosaic5", Price: 49, Units: 5}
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
		{"offer expired before the charge: the Stars are taken", charge(stickerbot.InvoicePayload(stickerbot.ProProduct, alice.TgID, clockStart.Add(-48*time.Hour)), "XTR", 99), pro, ""},
		{"bound to another payer", charge(stickerbot.InvoicePayload(stickerbot.ProProduct, alice.TgID+1, clockStart), "XTR", 99), pro, stickerbot.IssuePayerMismatch},
		{"another bot's reference", charge(ref("tools", stickerbot.ProProduct), "XTR", 99), stickerbot.Offer{}, stickerbot.IssueUnknownOffer},
		{"reference to an unknown product", charge(ref(stickerbot.BotName, "pro60"), "XTR", 99), stickerbot.Offer{}, stickerbot.IssueUnknownOffer},
		{"amount off the offer", charge(bound, "XTR", 149), stickerbot.Offer{}, stickerbot.IssueUnknownOffer},
		{"not a plain Stars charge", charge(bound, "", 99), stickerbot.Offer{}, stickerbot.IssueUnknownOffer},
		{"unknown product", charge("pro60:101", "XTR", 99), stickerbot.Offer{}, stickerbot.IssueUnknownOffer},
		{"malformed payload", charge("pro30:", "XTR", 99), stickerbot.Offer{}, stickerbot.IssueUnknownOffer},
		{"malformed reference", charge("m1:stickers:pro30:abc:1", "XTR", 99), stickerbot.Offer{}, stickerbot.IssueUnknownOffer},
		{"one mosaic, expired", charge(ref(stickerbot.BotName, "mosaic1"), "XTR", 15), one, ""},
		{"five mosaics, expired", charge(ref(stickerbot.BotName, "mosaic5"), "XTR", 49), five, ""},
		{"five mosaics for the price of one", charge(ref(stickerbot.BotName, "mosaic5"), "XTR", 15), stickerbot.Offer{}, stickerbot.IssueUnknownOffer},
		{
			"five mosaics of another payer", charge(stickerbot.InvoicePayload("mosaic5", alice.TgID+1, clockStart), "XTR", 49),
			five, stickerbot.IssuePayerMismatch,
		},
		{"mosaics never had a legacy form", charge("mosaic1:101", "XTR", 15), stickerbot.Offer{}, stickerbot.IssueUnknownOffer},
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
