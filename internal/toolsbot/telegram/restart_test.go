package telegram_test

import (
	"strings"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"
)

// The bot remembers only the albums that are arriving or were just answered. A
// restart forgets them, which costs at most one more answer: no dialogue and no
// file waits in memory.
func TestRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t)
		e.send(part("alb", photo))
		wait(longerThanAnAlbum)
		require.Len(t, e.api.all(), 1)

		e.restart()
		e.send(part("alb", photo))
		wait(longerThanAnAlbum)
		require.Len(t, e.api.all(), 2, "the rest of the album is an album of its own")

		e.send(text("/cancel"))
		calls := e.api.all()
		require.Len(t, calls, 3)
		require.True(t, strings.HasPrefix(calls[2].text, cancelled), "there is still nothing to cancel")
	})
}
