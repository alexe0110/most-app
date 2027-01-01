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
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/platform/fileop"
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

// A name given at the same time does not bring a taken album back.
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
			s.update("t", 1, func(a convAlbum) (convAlbum, bool) { a.title = "Маршрут"; return a, true })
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
	t.Run("an update is the owner's and renews the life", func(t *testing.T) {
		rename := func(a convAlbum) (convAlbum, bool) { a.title = "Маршрут"; return a, a.user == "u1" }
		s.put("u", 1, convAlbum{user: "u1"})
		s.put("other", 1, convAlbum{user: "u2"})
		now = now.Add(tokenTTL - time.Second)
		_, ok := s.update("u", 2, rename)
		require.False(t, ok, "foreign")
		_, ok = s.update("other", 1, rename)
		require.False(t, ok, "refused")
		_, ok = s.update("unknown", 1, rename)
		require.False(t, ok)
		a, _ := s.peek("u", 1)
		require.Empty(t, a.title)

		a, ok = s.update("u", 1, rename)
		require.True(t, ok)
		require.Equal(t, "Маршрут", a.title)
		now = now.Add(tokenTTL - time.Second)
		_, ok = s.peek("other", 1)
		require.False(t, ok, "a refused update does not renew")
		a, ok = s.take("u", 1)
		require.True(t, ok, "still the same owner's")
		require.Equal(t, "Маршрут", a.title)

		_, ok = s.update("u", 1, rename)
		require.False(t, ok, "a taken token does not come back")
		s.put("u", 1, convAlbum{user: "u1"})
		now = now.Add(tokenTTL + time.Second)
		_, ok = s.update("u", 1, rename)
		require.False(t, ok, "nor does an expired one")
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

// A name is asked for and taken only from the user whose album it is, and only while
// there is no PDF; none is taken before it is asked for. The choice can be shown again
// for as long as the album is remembered.
func TestAlbumRef(t *testing.T) {
	t.Parallel()
	svc, _ := docsbottest.NewDeps(docsbottest.FakeStorage{})
	owner := AlbumRef{Token: "t", User: "u1", TgUser: 1}
	tests := []struct {
		name           string
		ref            AlbumRef
		album          convAlbum
		title, refusal string
		choice         bool
	}{
		{"an album with a caption", owner, convAlbum{title: "Отпуск"}, "Отпуск", "", true},
		{"another Telegram user", AlbumRef{Token: "t", User: "u1", TgUser: 2}, convAlbum{asked: true}, "", TextAlbumOld, false},
		{"another account", AlbumRef{Token: "t", User: "u2", TgUser: 1}, convAlbum{asked: true}, "", TextAlbumOld, false},
		{"another album", AlbumRef{Token: "t2", User: "u1", TgUser: 1}, convAlbum{asked: true}, "", TextAlbumOld, false},
		{"the PDF is in the chat", owner, convAlbum{asked: true, pdf: docsbot.IncomingFile{FileID: "f"}}, "", TextAlbumOld, true},
		{"photos over the limit", owner, convAlbum{images: []AlbumImage{{Size: fileop.MaxPhotosBytes}, {Size: 1}}}, "", tooBigText(), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := New(Deps{Log: slog.New(slog.DiscardHandler), Svc: svc})
			tt.album.user, tt.album.question = "u1", "<b>?</b>"
			c.albums.put("t", 1, tt.album)
			takesNoName := func() {
				require.False(t, c.AwaitsName(tt.ref))
				c.BuildNamed(t.Context(), nil, tt.ref, "Маршрут") // does nothing: there is no bot to use
				album, kept := c.albums.peek("t", 1)
				require.True(t, kept)
				require.Equal(t, tt.album.title, album.title)
			}

			takesNoName()
			title, refusal := c.ProposedTitle(tt.ref)
			require.Equal(t, []string{tt.title, tt.refusal}, []string{title, refusal})
			question, kb, ok := c.Choice(tt.ref)
			require.Equal(t, tt.choice, ok)
			if ok {
				require.Equal(t, "<b>?</b>", question)
				require.Equal(t, tt.album.choiceKeyboard("t"), kb)
			}
			if refusal != "" {
				takesNoName()
				return
			}
			require.True(t, c.AwaitsName(tt.ref))
		})
	}
}

// The prompt for a name lives on past the time the album had left when it was shown.
func TestProposedTitle_keepsTheAlbumForThePrompt(t *testing.T) {
	t.Parallel()
	now := time.Now()
	svc, _ := docsbottest.NewDeps(docsbottest.FakeStorage{})
	c := New(Deps{Log: slog.New(slog.DiscardHandler), Svc: svc})
	c.albums = newTokenMap[convAlbum](func() time.Time { return now })
	c.albums.put("t", 1, convAlbum{user: "u1"})
	now = now.Add(tokenTTL - time.Second)

	_, refusal := c.ProposedTitle(AlbumRef{Token: "t", User: "u1", TgUser: 1})

	require.Empty(t, refusal)
	now = now.Add(tokenTTL)
	_, _, ok := c.Choice(AlbumRef{Token: "t", User: "u1", TgUser: 1})
	require.True(t, ok)
}
