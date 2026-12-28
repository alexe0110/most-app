package converter

import (
	"log/slog"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

func TestTokenMap_putEvictsExpired(t *testing.T) {
	t.Parallel()
	now := time.Now()
	s := newTokenMap[convAlbum](func() time.Time { return now })
	s.put("a", 1, convAlbum{})
	now = now.Add(tokenTTL + time.Minute)
	s.put("b", 1, convAlbum{})
	require.Equal(t, 1, s.m.Len())
}

func TestAlbumStore(t *testing.T) {
	t.Parallel()
	now := time.Now()
	s := newTokenMap[convAlbum](func() time.Time { return now })
	s.put("t", 1, convAlbum{user: "u1", group: "g"})

	_, ok := s.peek("t", 2)
	require.False(t, ok, "foreign user can't peek")
	_, ok = s.take("t", 2)
	require.False(t, ok, "foreign user can't take")
	_, ok = s.peek("t", 1)
	require.True(t, ok)
	_, ok = s.take("t", 1)
	require.True(t, ok)
	_, ok = s.take("t", 1)
	require.False(t, ok, "double tap acts once")

	s.put("e", 1, convAlbum{user: "u1"})
	now = now.Add(tokenTTL + time.Second)
	_, ok = s.peek("e", 1)
	require.False(t, ok)
	_, ok = s.take("e", 1)
	require.False(t, ok)
}

func TestTokenMap_concurrent(_ *testing.T) {
	albums := newTokenMap[convAlbum](time.Now)

	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tok := strconv.Itoa(i)
			albums.put(tok, 1, convAlbum{user: "u"})
			albums.peek(tok, 1)
			albums.take(tok, 1)
		}()
	}
	wg.Wait()
}

func TestTokenMap_singleWinnerOnConcurrentTake(t *testing.T) {
	t.Parallel()
	s := newTokenMap[convAlbum](time.Now)
	s.put("t", 1, convAlbum{})

	var wins int
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, ok := s.take("t", 1); ok {
				mu.Lock()
				wins++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	require.Equal(t, 1, wins)
}

// The stores keep file ids and sizes, never file bytes: a few users with twenty
// photos each must not be able to exhaust memory.
func TestStores_holdNoBytes(t *testing.T) {
	t.Parallel()
	var walk func(path string, typ reflect.Type, seen map[reflect.Type]bool)
	walk = func(path string, typ reflect.Type, seen map[reflect.Type]bool) {
		switch typ.Kind() {
		case reflect.Slice, reflect.Array, reflect.Pointer:
			if typ.Elem().Kind() == reflect.Uint8 && typ.Kind() != reflect.Pointer {
				require.Failf(t, "bytes in a store", "%s is %s", path, typ)
			}
			walk(path+"[]", typ.Elem(), seen)
		case reflect.Map:
			walk(path+"[key]", typ.Key(), seen)
			walk(path+"[value]", typ.Elem(), seen)
		case reflect.Struct:
			if seen[typ] {
				return
			}
			seen[typ] = true
			for i := range typ.NumField() {
				f := typ.Field(i)
				walk(path+"."+f.Name, f.Type, seen)
			}
		case reflect.Interface, reflect.Func, reflect.Chan, reflect.UnsafePointer:
			require.Failf(t, "opaque field in a store", "%s is %s: it could hide bytes", path, typ)
		}
	}

	walk("album", reflect.TypeFor[convAlbum](), map[reflect.Type]bool{})
	walk("link", reflect.TypeFor[albumLink](), map[reflect.Type]bool{})
}

func TestTokenMap_ownership(t *testing.T) {
	t.Parallel()
	now := time.Now()
	s := newTokenMap[convAlbum](func() time.Time { return now })

	t.Run("a foreign peek and take leave the token to its owner", func(t *testing.T) {
		s.put("a", 1, convAlbum{user: "u1"})
		_, ok := s.peek("a", 2)
		require.False(t, ok)
		_, ok = s.take("a", 2)
		require.False(t, ok)
		_, ok = s.take("a", 0)
		require.False(t, ok, "the zero owner owns nothing")
		r, ok := s.take("a", 1)
		require.True(t, ok)
		require.Equal(t, docsbot.UserID("u1"), r.user)
	})
	t.Run("peek does not consume", func(t *testing.T) {
		s.put("b", 1, convAlbum{})
		for range 3 {
			_, ok := s.peek("b", 1)
			require.True(t, ok)
		}
		_, ok := s.take("b", 1)
		require.True(t, ok)
		_, ok = s.peek("b", 1)
		require.False(t, ok, "taken")
	})
	t.Run("putting a token back renews its life and keeps one owner", func(t *testing.T) {
		s.put("c", 1, convAlbum{})
		now = now.Add(tokenTTL - time.Second)
		v, ok := s.take("c", 1)
		require.True(t, ok)
		s.put("c", 1, v) // a failed run gives the token back
		now = now.Add(tokenTTL - time.Second)
		_, ok = s.peek("c", 1)
		require.True(t, ok, "the retry got a fresh TTL")

		s.put("c", 2, convAlbum{}) // the same token under another owner replaces it
		_, ok = s.peek("c", 1)
		require.False(t, ok)
		_, ok = s.peek("c", 2)
		require.True(t, ok)
	})
	t.Run("an expired token is gone for the owner too", func(t *testing.T) {
		s.put("d", 1, convAlbum{})
		now = now.Add(tokenTTL + time.Second)
		_, ok := s.peek("d", 1)
		require.False(t, ok)
		_, ok = s.take("d", 1)
		require.False(t, ok)
	})
}

func TestTokenMap_foreignPressesNeverWinARace(t *testing.T) {
	t.Parallel()
	s := newTokenMap[convAlbum](time.Now)
	s.put("t", 1, convAlbum{user: "u1"})

	var owner, foreign int
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			who := int64(1 + i%2) // half the presses are somebody else's
			_, ok := s.take("t", who)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case ok && who == 1:
				owner++
			case ok:
				foreign++
			}
		}()
	}
	wg.Wait()

	require.Equal(t, 1, owner, "the owner's double tap acts once")
	require.Zero(t, foreign)
}

func TestTokenMap_isBoundedByTheCap(t *testing.T) {
	t.Parallel()
	s := &tokenMap[convAlbum]{m: tg.NewTTLMap[string, owned[convAlbum]](tokenTTL, 5, time.Now)}

	for i := range 20 {
		s.put(strconv.Itoa(i), 1, convAlbum{})
	}

	require.Equal(t, 5, s.m.Len(), "a flood of albums does not pile up")
}

// The stores are bounded in time and in number. A stored PDF is linked to its photos
// for as long as it may wait for a category.
func TestStores_areBoundedByTTLAndCap(t *testing.T) {
	t.Parallel()
	c := New(Deps{Log: slog.New(slog.DiscardHandler)})

	require.Equal(t, tokenTTL, c.albums.m.TTL())
	require.Equal(t, tg.MaxStoreEntries, c.albums.m.Limit())
	require.Equal(t, docsbot.PendingTTL, c.links.TTL())
	require.Equal(t, tg.MaxStoreEntries, c.links.Limit())
}
