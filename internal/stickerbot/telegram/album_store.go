package telegram

import (
	"slices"

	"github.com/alexe0110/most-app/internal/platform/tg"
)

// maxAsked is how many prompts of a user a typed emoji may still reach; the
// buttons of older ones work as before.
const maxAsked = 10

// setAlbum stores an album and gives its next screen a token, so a button left
// from an earlier screen does nothing.
func (s *stores) setAlbum(a *album) {
	if a.tok != "" {
		s.albumToks.Delete(a.tok)
		s.used.Set(a.tok, a.key.user)
	}
	a.tok = tg.NewToken()
	s.albumToks.Set(a.tok, a.key)
	s.albums.Set(a.key, *a)
}

// albumBy finds the user's album by the token of its current screen.
func (s *stores) albumBy(tok string, user int64, stage albumStage) (album, bool) {
	key, ok := s.albumToks.Get(tok)
	if !ok || key.user != user {
		return album{}, false
	}
	a, ok := s.albums.Get(key)
	return a, ok && a.tok == tok && a.stage == stage
}

// dropBatch ends the album if it is still at the batch a was started with:
// nothing of it can be tried again.
func (s *stores) dropBatch(a album) {
	if cur, ok := s.albumBy(a.tok, a.key.user, albumRunning); ok {
		cur.stage, cur.images, cur.stop = albumDone, nil, nil
		s.setAlbum(&cur)
	}
}

// prompt is a question about emoji: an image's, by its token, or an album's.
type prompt struct {
	image string
	album albumKey
}

// askedNow makes p the newest prompt of the user: its question is a new message,
// below all the others. A question that is an edit of an old message keeps the
// place it has: a typed emoji is for the lowest one in the chat.
func (s *stores) askedNow(user int64, p prompt) {
	ps, _ := s.asked.Get(user)
	ps = append(slices.DeleteFunc(slices.Clone(ps), func(q prompt) bool { return q == p }), p)
	s.asked.Set(user, ps[max(0, len(ps)-maxAsked):])
}

// askedInstead gives p the place of old: its question took over the message.
func (s *stores) askedInstead(user int64, old, p prompt) {
	ps, _ := s.asked.Get(user)
	if i := slices.Index(ps, old); i >= 0 {
		ps = slices.Clone(ps)
		ps[i] = p
		s.asked.Set(user, ps)
	}
}

// typedAlbum is the album an emoji typed now is for: the newest of the user's
// prompts still waiting, unless that one is an image's.
func (s *stores) typedAlbum(user int64) (album, bool) {
	ps, _ := s.asked.Get(user)
	for _, p := range slices.Backward(ps) {
		if a, ok := s.albums.Get(p.album); ok && a.stage == albumWaiting {
			return a, true
		}
		if _, used := s.used.Get(p.image); !used && s.latest(p.image, user) {
			break
		}
	}
	return album{}, false
}

// eachAlbum calls see for every album of the user; see must not use the stores.
func (s *stores) eachAlbum(user int64, see func(album)) {
	s.albums.DeleteFunc(func(k albumKey, a album) bool {
		if k.user == user {
			see(a)
		}
		return false // only a look: the map has no other way to list its entries
	})
}

// stopAlbums keeps the user's running and waiting batches from starting
// another image.
func (s *stores) stopAlbums(user int64) {
	s.eachAlbum(user, func(a album) {
		if a.stage == albumRunning {
			a.stop()
		}
	})
}

// adding reports whether a batch of the user is running.
func (s *stores) adding(user int64) bool {
	running := false
	s.eachAlbum(user, func(a album) { running = running || a.stage == albumRunning })
	return running
}

// forgetAlbums drops the user's albums, and those whose parts were collected by
// now but are not stored yet.
func (s *stores) forgetAlbums(user int64) {
	s.albums.DeleteFunc(func(k albumKey, _ album) bool { return k.user == user })
	s.albumToks.DeleteFunc(func(_ string, k albumKey) bool { return k.user == user })
	s.asked.Delete(user)
	s.wiped.Set(user, s.now())
}

// forgotten reports whether the user deleted their data after the album came.
func (s *stores) forgotten(user int64, c collected) bool {
	at, ok := s.wiped.Get(user)
	return ok && !c.since.After(at)
}
