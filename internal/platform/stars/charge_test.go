package stars_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/stars"
)

func TestClassify(t *testing.T) {
	t.Parallel()
	live := stars.Charge{ID: "ch", Payer: 100, Currency: stars.Currency, Amount: 99, Source: stars.SourceUpdate}
	ledger := live
	ledger.Source = stars.SourceLedger
	with := func(c stars.Charge, edit func(*stars.Charge)) stars.Charge {
		edit(&c)
		return c
	}
	tests := []struct {
		name   string
		charge stars.Charge
		want   stars.Kind
	}{
		{"live one-time", live, stars.KindInitial},
		{"live first recurring", with(live, func(c *stars.Charge) { c.Recurring, c.FirstRecurring = true, true }), stars.KindInitial},
		{"live renewal", with(live, func(c *stars.Charge) { c.Recurring = true }), stars.KindRenewal},
		{"live first but not recurring: contradicts itself", with(live, func(c *stars.Charge) { c.FirstRecurring = true }), stars.KindUnknown},
		{"ledger one-time", ledger, stars.KindInitial},
		{"ledger fractional one-time: the bot decides", with(ledger, func(c *stars.Charge) { c.Fractional = true }), stars.KindInitial},
		{"ledger subscription: no is_recurring", with(ledger, func(c *stars.Charge) { c.SubscriptionPeriod = stars.SubscriptionPeriod }), stars.KindUnknown},
		{"ledger refund", stars.Charge{ID: "ch", Payer: 100, Refund: true, Source: stars.SourceLedger}, stars.KindRefund},
		{"refund without a payer is still a refund", stars.Charge{ID: "ch", Refund: true, Source: stars.SourceLedger}, stars.KindRefund},
		{"no charge id", with(live, func(c *stars.Charge) { c.ID = "" }), stars.KindUnknown},
		{"no payer", with(live, func(c *stars.Charge) { c.Payer = 0 }), stars.KindUnknown},
		{"no source", with(live, func(c *stars.Charge) { c.Source = 0 }), stars.KindUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tt.want, stars.Classify(tt.charge))
		})
	}
}

func TestCharge_PaidUntil(t *testing.T) {
	t.Parallel()
	end := time.Date(2027, 1, 12, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		charge stars.Charge
		want   time.Time
		ok     bool
	}{
		{"renewal: Telegram's date, not the old end plus a period", stars.Charge{Recurring: true, ExpiresAt: end}, end, true},
		{"first recurring", stars.Charge{Recurring: true, FirstRecurring: true, ExpiresAt: end}, end, true},
		{"renewal without a date: insufficient facts", stars.Charge{Recurring: true}, time.Time{}, false},
		{"one-time: the bot's own period", stars.Charge{ExpiresAt: end}, time.Time{}, false},
		{"ledger subscription", stars.Charge{SubscriptionPeriod: stars.SubscriptionPeriod, Source: stars.SourceLedger}, time.Time{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := tt.charge.PaidUntil()
			require.Equal(t, tt.ok, ok)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestSubscription_Event(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		sub    stars.Subscription
		kind   stars.Kind
		event  bool
		active bool
	}{
		{"running and renewing: nothing happened", stars.Subscription{ExpiresAt: now.Add(time.Hour)}, "", false, true},
		{"canceled, access remains", stars.Subscription{ExpiresAt: now.Add(10 * 24 * time.Hour), Canceled: true}, stars.KindCancellation, true, true},
		{"paid period over", stars.Subscription{ExpiresAt: now}, stars.KindExpiration, true, false},
		{"canceled and over", stars.Subscription{ExpiresAt: now.Add(-time.Hour), Canceled: true}, stars.KindExpiration, true, false},
		{"end unknown", stars.Subscription{Canceled: true}, stars.KindUnknown, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			kind, event := tt.sub.Event(now)
			require.Equal(t, tt.event, event)
			require.Equal(t, tt.kind, kind)
			require.Equal(t, tt.active, tt.sub.Active(now))
		})
	}
}
