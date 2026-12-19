package telegram_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
	"github.com/alexe0110/most-app/internal/stickerbot/telegram"
)

func TestWatch(t *testing.T) {
	ledger := ledgerAPI(t, map[int][]ledgerRow{}) // the ledger does not load yet
	repo := stickerbottest.NewFakeRepo(ledgerNow)
	deps := ledgerDeps(ledger, repo, payers(100, 200))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stopped := make(chan error, 1)
	go func() {
		ledger.Watch(ctx, deps, 0, telegram.Schedule{
			Every: time.Millisecond, RetryMin: time.Millisecond, RetryMax: 4 * time.Millisecond,
		})
		stopped <- nil
	}()

	require.Eventually(t, func() bool { return ledger.readCount() >= 3 },
		stickerbottest.HangGuard, time.Millisecond, "failed passes are retried")
	ledger.setPage(0, []ledgerRow{invoicePayment("first", 100)})
	requireNoticed(t, ledger, 1)
	ledger.setPage(0, []ledgerRow{invoicePayment("first", 100), invoicePayment("second", 200)})
	requireNoticed(t, ledger, 2)

	cancel()
	require.NoError(t, stickerbottest.RequireReturn(t, stopped))
	for _, charge := range []string{"first", "second"} {
		_, err := repo.Payment(t.Context(), charge)
		require.NoError(t, err, "%s is recorded", charge)
	}
	delivered := ledger.delivered(t)
	require.Len(t, delivered, 2, "each payer hears once")
	require.Contains(t, delivered[200], "Нашёл твою оплату")
}

// requireNoticed waits for a pass in flight to tell the nth payer; the notice
// follows the charge's write.
func requireNoticed(t *testing.T, l *ledger, n int) {
	t.Helper()
	require.Eventually(t, func() bool { return len(l.api.all("sendMessage")) >= n },
		stickerbottest.HangGuard, time.Millisecond, "notice %d is sent", n)
}

func TestScheduleBackoff(t *testing.T) {
	s := telegram.ReconcileSchedule()
	tests := []struct {
		name       string
		prev, want time.Duration
	}{
		{name: "first failure", prev: 0, want: time.Minute},
		{name: "doubles", prev: time.Minute, want: 2 * time.Minute},
		{name: "never below the minimum", prev: 10 * time.Second, want: time.Minute},
		{name: "capped", prev: 20 * time.Minute, want: 30 * time.Minute},
		{name: "stays at the cap", prev: 30 * time.Minute, want: 30 * time.Minute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, telegram.Backoff(s, tt.prev))
		})
	}
}
