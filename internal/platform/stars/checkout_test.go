package stars_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/stars"
)

func TestCatalog_Check(t *testing.T) {
	t.Parallel()
	now := expiry.Add(-time.Hour)
	catalog := stars.Catalog{Bot: "stickers", Prices: map[string]int{"pro30": 99}}
	ref := func(bot, product string, payer int64, expires time.Time) string {
		return stars.OrderRef{Bot: bot, Product: product, Payer: payer, Expires: expires}.String()
	}
	valid := ref("stickers", "pro30", 100, expiry)
	tests := []struct {
		name     string
		payload  string
		currency string
		amount   int
		payer    int64
		err      error // nil: passes
	}{
		{"current offer of this payer", valid, stars.Currency, 99, 100, nil},
		{"legacy payload", "pro30:100", stars.Currency, 99, 100, stars.ErrMalformed},
		{"garbage", "old", stars.Currency, 99, 100, stars.ErrMalformed},
		{"another bot's order, same payer and product", ref("tools", "pro30", 100, expiry), stars.Currency, 99, 100, stars.ErrForeignBot},
		{"another payer's order", valid, stars.Currency, 99, 101, stars.ErrNotPayer},
		{"query without a payer", valid, stars.Currency, 99, 0, stars.ErrNotPayer},
		{"expired a second ago", ref("stickers", "pro30", 100, now.Add(-time.Second)), stars.Currency, 99, 100, stars.ErrExpired},
		{"expires right now", ref("stickers", "pro30", 100, now), stars.Currency, 99, 100, stars.ErrExpired},
		{"old product no longer on sale", ref("stickers", "pro7", 100, expiry), stars.Currency, 99, 100, stars.ErrNotOnSale},
		{"wrong currency", valid, "USD", 99, 100, stars.ErrPrice},
		{"price changed", valid, stars.Currency, 149, 100, stars.ErrPrice},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := catalog.Check(stars.PreCheckout{
				Payload: tt.payload, Currency: tt.currency, Amount: tt.amount, Payer: tt.payer,
			}, now)
			if tt.err != nil {
				require.ErrorIs(t, err, tt.err)
				require.Equal(t, stars.OrderRef{}, got)
				return
			}
			require.NoError(t, err)
			require.Equal(t, stars.OrderRef{Bot: "stickers", Product: "pro30", Payer: 100, Expires: expiry}, got)
		})
	}
}
