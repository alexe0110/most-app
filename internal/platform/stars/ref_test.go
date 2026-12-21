package stars_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/stars"
)

var expiry = time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

func TestOrderRef_roundTrip(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("z", 32)
	tests := []struct {
		name string
		ref  stars.OrderRef
		want string
	}{
		{
			"stickers pro",
			stars.OrderRef{Bot: "stickers", Product: "pro30", Payer: 100, Expires: expiry},
			"m1:stickers:pro30:100:1797242400",
		},
		{
			"longest codes and ids fit the payload limit",
			stars.OrderRef{Bot: long, Product: long, Payer: 1<<63 - 1, Expires: time.Unix(1<<40, 0).UTC()},
			"m1:" + long + ":" + long + ":9223372036854775807:1099511627776",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.True(t, tt.ref.Valid())
			require.Equal(t, tt.want, tt.ref.String())
			require.LessOrEqual(t, len(tt.ref.String()), stars.MaxPayloadBytes)

			got, ok := stars.ParseOrderRef(tt.ref.String())

			require.True(t, ok)
			require.Equal(t, tt.ref, got)
		})
	}
}

func TestParseOrderRef_rejects(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, payload string
	}{
		{"empty", ""},
		{"legacy unbound", "pro30"},
		{"legacy bound", "pro30:100"},
		{"another version", "m2:stickers:pro30:100:1797242400"},
		{"missing part", "m1:stickers:pro30:100"},
		{"extra part", "m1:stickers:pro30:100:1797242400:1"},
		{"empty bot", "m1::pro30:100:1797242400"},
		{"upper case bot", "m1:Stickers:pro30:100:1797242400"},
		{"bot too long", "m1:" + strings.Repeat("a", 33) + ":pro30:100:1797242400"},
		{"product with a dash", "m1:stickers:pro-30:100:1797242400"},
		{"payer zero", "m1:stickers:pro30:0:1797242400"},
		{"payer negative", "m1:stickers:pro30:-100:1797242400"},
		{"payer with a sign", "m1:stickers:pro30:+100:1797242400"},
		{"payer with a leading zero", "m1:stickers:pro30:0100:1797242400"},
		{"payer not a number", "m1:stickers:pro30:abc:1797242400"},
		{"payer overflows", "m1:stickers:pro30:9223372036854775808:1797242400"},
		{"expiry zero", "m1:stickers:pro30:100:0"},
		{"expiry not a number", "m1:stickers:pro30:100:tomorrow"},
		{"over the payload limit", "m1:stickers:pro30:100:1797242400" + strings.Repeat("0", 100)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, ok := stars.ParseOrderRef(tt.payload)
			require.False(t, ok)
		})
	}
}

func TestOrderRef_Valid(t *testing.T) {
	t.Parallel()
	ok := stars.OrderRef{Bot: "stickers", Product: "pro30", Payer: 100, Expires: expiry}
	tests := []struct {
		name string
		edit func(*stars.OrderRef)
		want bool
	}{
		{"complete", func(*stars.OrderRef) {}, true},
		{"no bot", func(r *stars.OrderRef) { r.Bot = "" }, false},
		{"bot with a colon", func(r *stars.OrderRef) { r.Bot = "a:b" }, false},
		{"no product", func(r *stars.OrderRef) { r.Product = "" }, false},
		{"no payer", func(r *stars.OrderRef) { r.Payer = 0 }, false},
		{"no expiry", func(r *stars.OrderRef) { r.Expires = time.Time{} }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := ok
			tt.edit(&r)
			require.Equal(t, tt.want, r.Valid())
			_, parsed := stars.ParseOrderRef(r.String())
			require.Equal(t, tt.want, parsed, "only a valid reference parses back")
		})
	}
}
