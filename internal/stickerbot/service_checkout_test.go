package stickerbot_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

func TestCheckout(t *testing.T) {
	t.Parallel()
	boom := errors.New("db down")
	valid := stickerbot.Checkout{
		Payload: stickerbot.InvoicePayload(stickerbot.ProProduct, alice.TgID, clockStart), Currency: "XTR", Amount: stickerbot.ProPrice, Payer: alice.TgID,
	}
	stale := valid
	stale.Payload = stickerbot.ProProduct
	expired := valid
	expired.Payload = stickerbot.InvoicePayload(stickerbot.ProProduct, alice.TgID, clockStart.Add(-stickerbot.OfferTTL))
	tests := []struct {
		name  string
		c     stickerbot.Checkout
		db    error // Ready fails with it, if set
		err   error // the error, by errors.Is; nil: confirmed
		asked int   // Ready calls
	}{
		{"stale invoice: storage not asked", stale, nil, stickerbot.ErrBadOrder, 0},
		{"expired by the service clock", expired, nil, stickerbot.ErrBadOrder, 0},
		{"storage down", valid, boom, boom, 1},
		{"ready", valid, nil, nil, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := defaultEnv()
			e.repo.Fail("Ready", tt.db)

			err := e.svc.Checkout(context.Background(), tt.c)

			if tt.err == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, tt.err)
			}
			if !errors.Is(tt.err, stickerbot.ErrBadOrder) {
				require.NotErrorIs(t, err, stickerbot.ErrBadOrder, "a busy storage is no stale invoice")
			}
			require.Equal(t, tt.asked, e.repo.Count("Ready"))
		})
	}
}

// The switch decides what is offered and ordered; Pro is always sold.
func TestOrder(t *testing.T) {
	t.Parallel()
	tests := []struct {
		product string
		offer   stickerbot.Offer
		off     error // while mosaics are not on sale
		on      error
	}{
		{"pro30", stickerbot.ProOffer(), nil, nil},
		{"mosaic1", stickerbot.Offer{Product: "mosaic1", Price: 15, Units: 1}, stickerbot.ErrNotOnSale, nil},
		{"mosaic5", stickerbot.Offer{Product: "mosaic5", Price: 49, Units: 5}, stickerbot.ErrNotOnSale, nil},
		{"mosaic9", stickerbot.Offer{}, stickerbot.ErrNotOnSale, stickerbot.ErrNotOnSale},
		{"", stickerbot.Offer{}, stickerbot.ErrNotOnSale, stickerbot.ErrNotOnSale},
	}
	for _, tt := range tests {
		for sales, want := range map[bool]error{false: tt.off, true: tt.on} {
			t.Run(fmt.Sprintf("%s, mosaics on sale: %t", tt.product, sales), func(t *testing.T) {
				t.Parallel()
				e := newEnv(stickerbottest.FakeConverter{}, stickerbot.WithMosaicSales(sales))

				o, err := e.svc.Order(tt.product, alice.TgID)

				require.ErrorIs(t, err, want)
				require.Len(t, e.svc.MosaicOffers(), map[bool]int{false: 0, true: 2}[sales])
				if want != nil {
					return
				}
				require.Equal(t, tt.offer, o.Offer)
				checkout := stickerbot.Checkout{Payload: o.Payload, Currency: "XTR", Amount: o.Offer.Price, Payer: alice.TgID}
				require.NoError(t, e.svc.Checkout(t.Context(), checkout))
				e.advance(stickerbot.OfferTTL)
				require.ErrorIs(t, e.svc.Checkout(t.Context(), checkout), stickerbot.ErrBadOrder, "a day later")
			})
		}
	}
}
