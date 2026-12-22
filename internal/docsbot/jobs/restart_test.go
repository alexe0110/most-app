package jobs

import (
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
)

func TestOwnerGateRestartLosesOnlyDeadJobs(t *testing.T) {
	const user = docsbot.UserID("u")
	locker := &countingLocker{slotsWon: true}
	before := NewOwnerGate(locker, 1)
	_, _, err := acquireCloudWork(t.Context(), locker, before, slog.New(slog.DiscardHandler), user, "d1")
	require.NoError(t, err)

	// The process dies holding the owner's only slot: its count goes with it,
	// and Postgres frees the advisory slot when the session closes. The new
	// process starts with no count, so the owner's next job is not held back.
	after := NewOwnerGate(locker, 1)
	_, release, err := acquireCloudWork(t.Context(), locker, after, slog.New(slog.DiscardHandler), user, "d2")
	require.NoError(t, err)
	release()
	require.Empty(t, after.running)
}
