package stickerbot_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

func TestCheckout(t *testing.T) {
	t.Parallel()
	boom := errors.New("db down")
	valid := stickerbot.Checkout{
		Payload: stickerbot.InvoicePayload(alice.TgID, clockStart), Currency: "XTR", Amount: stickerbot.ProPrice, Payer: alice.TgID,
	}
	stale := valid
	stale.Payload = stickerbot.ProProduct
	expired := valid
	expired.Payload = stickerbot.InvoicePayload(alice.TgID, clockStart.Add(-stickerbot.OfferTTL))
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
