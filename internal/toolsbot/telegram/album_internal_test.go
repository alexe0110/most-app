package telegram

import (
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/tg"
)

func TestAlbums_bounded(t *testing.T) {
	a := newAlbums(func(time.Duration, func()) func() bool { return func() bool { return true } })
	for i := range tg.MaxStoreEntries + 5 {
		a.parts.Add(albumKey{group: strconv.Itoa(i)}, func(*received) {}, func(received) {})
	}
	require.Equal(t, tg.MaxStoreEntries, a.parts.Len())
	require.Equal(t, tg.MaxStoreEntries, a.answered.Limit())
}

func TestAlbums_claim(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := newAlbums(nil)
		key := albumKey{chat: 1, group: "alb"}
		require.True(t, a.claim(key))
		require.False(t, a.claim(key), "answered already")
		require.True(t, a.claim(albumKey{chat: 2, group: "alb"}), "another chat")

		time.Sleep(answeredTTL + time.Second)

		require.True(t, a.claim(key), "the mark is forgotten")
	})
}

func TestAlbums_drop(t *testing.T) {
	a := newAlbums(func(time.Duration, func()) func() bool { return func() bool { return true } })
	key, other := albumKey{chat: 1, group: "alb"}, albumKey{chat: 2, group: "alb"}
	for _, k := range []albumKey{key, other} {
		a.parts.Add(k, func(*received) {}, func(received) {})
	}

	require.True(t, a.drop(key.chat))

	require.Equal(t, 1, a.parts.Len(), "another chat keeps its album")
	require.False(t, a.claim(key), "the parts to come get no answer")
	require.True(t, a.claim(other))
	require.False(t, a.drop(key.chat), "nothing is arriving any more")
}
