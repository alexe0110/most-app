package telegram

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/tg"
)

// The marks are bounded in time and in number, and each is of one payer.
func TestMissedCharges(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	m := newMissedCharges(func() time.Time { return now })
	m.add("a1", 1)
	m.add("a2", 1)
	m.add("b1", 2)
	require.ElementsMatch(t, []string{"a1", "a2"}, m.of(1))
	require.Equal(t, []string{"b1"}, m.of(2))
	require.Empty(t, m.of(3))

	m.forget([]string{"a1", "unknown"})
	require.Equal(t, []string{"a2"}, m.of(1))

	now = now.Add(missedChargeTTL + 1)
	require.Empty(t, m.of(1), "a charge that can never be recorded does not stop the sales forever")

	require.Equal(t, tg.MaxStoreEntries, m.payers.Limit())
}
