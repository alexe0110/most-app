package converter

import (
	"time"

	"github.com/alexe0110/most-app/internal/platform/tg"
)

// tokenTTL drops what a button acts on when it is left this long. A restart drops
// all of it.
const tokenTTL = 15 * time.Minute

// tokenMap holds values by a short token that rides in a button's callback data
// (a file id would not fit, and must not be logged). Each value belongs to one
// owner, a Telegram user id, and is taken at most once. Memory only: a restart or
// the TTL drops it, and the chat message stays.
type tokenMap[V any] struct {
	m *tg.TTLMap[string, owned[V]]
}

type owned[V any] struct {
	owner int64
	v     V
}

func newTokenMap[V any](now func() time.Time) *tokenMap[V] {
	return &tokenMap[V]{m: tg.NewTTLMap[string, owned[V]](tokenTTL, tg.MaxStoreEntries, now)}
}

// put stores v for owner under token, renewing its TTL.
func (s *tokenMap[V]) put(token string, owner int64, v V) {
	s.m.Set(token, owned[V]{owner: owner, v: v})
}

// take removes and returns the owner's value, so a double tap acts once. A token
// of another owner, an unknown or an expired one reports false; a foreign
// attempt does not burn the owner's token.
func (s *tokenMap[V]) take(token string, owner int64) (V, bool) {
	e, ok := s.m.TakeIf(token, func(e owned[V]) bool { return e.owner == owner })
	return e.v, ok
}

// update changes the owner's value in place, renewing its TTL; change may refuse it, see
// tg.TTLMap.Update. A value taken by now, expired or of another owner reports false.
func (s *tokenMap[V]) update(token string, owner int64, change func(V) (V, bool)) (V, bool) {
	e, ok := s.m.Update(token, func(e owned[V]) (owned[V], bool) {
		if e.owner != owner {
			return e, false
		}
		v, ok := change(e.v)
		return owned[V]{owner: owner, v: v}, ok
	})
	return e.v, ok
}

// peek returns the owner's value without removing it.
func (s *tokenMap[V]) peek(token string, owner int64) (V, bool) {
	e, ok := s.m.Get(token)
	if !ok || e.owner != owner {
		var zero V
		return zero, false
	}
	return e.v, true
}
