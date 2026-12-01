package oauth

import (
	"bytes"
	"sync"
	"time"

	"golang.org/x/oauth2"
)

const (
	// tokenCacheCap bounds the access-token cache; at the cap the expired
	// entries go first, then the ones closest to expiry.
	tokenCacheCap = 1000
	// tokenExpiryLeeway drops a cached access token this long before the
	// provider's expiry, so a request never starts with a token about to die.
	tokenExpiryLeeway = time.Minute
)

// tokenCache keeps access tokens in memory so a Client call does not refresh
// at the provider every time, and serializes refreshes per user so parallel
// calls share one. An entry lives at most until its token expires (TTL <=
// expires_in), and is valid only for the refresh token it was minted from:
// a reconnect stores a new ciphertext and so misses. Losing the cache on
// restart costs one extra refresh per user.
type tokenCache struct {
	mu      sync.Mutex
	entries map[string]cachedToken
	locks   map[string]*refLock
}

type cachedToken struct {
	refreshEnc []byte // ciphertext of the refresh token the access token came from
	tok        *oauth2.Token
	expiresAt  time.Time
}

// refLock is a per-key mutex; refs counts holders and waiters so the map entry
// goes away with the last of them.
type refLock struct {
	mu   sync.Mutex
	refs int
}

func newTokenCache() *tokenCache {
	return &tokenCache{entries: map[string]cachedToken{}, locks: map[string]*refLock{}}
}

func tokenKey(userID, bot string) string { return userID + "|" + bot }

// lock takes the per-key mutex and returns its unlock. The wait is bounded by
// the holder's refresh, which runs under requestTimeout.
func (c *tokenCache) lock(key string) (unlock func()) {
	c.mu.Lock()
	l, ok := c.locks[key]
	if !ok {
		l = &refLock{}
		c.locks[key] = l
	}
	l.refs++
	c.mu.Unlock()

	l.mu.Lock()
	return func() {
		l.mu.Unlock()
		c.mu.Lock()
		l.refs--
		if l.refs == 0 {
			delete(c.locks, key)
		}
		c.mu.Unlock()
	}
}

// get returns the cached token for key if it was minted from refreshEnc and
// has not expired at now.
func (c *tokenCache) get(key string, refreshEnc []byte, now time.Time) (*oauth2.Token, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok || !bytes.Equal(e.refreshEnc, refreshEnc) || !now.Before(e.expiresAt) {
		return nil, false
	}
	return e.tok, true
}

// put caches tok for key. A token without an expiry, or one already inside the
// leeway, is not cached: there is no TTL to bound it by.
func (c *tokenCache) put(key string, refreshEnc []byte, tok *oauth2.Token, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if tok.Expiry.IsZero() {
		delete(c.entries, key)
		return
	}
	expiresAt := tok.Expiry.Add(-tokenExpiryLeeway)
	if !now.Before(expiresAt) {
		delete(c.entries, key)
		return
	}
	if _, ok := c.entries[key]; !ok && len(c.entries) >= tokenCacheCap {
		c.makeRoom(now)
	}
	c.entries[key] = cachedToken{refreshEnc: refreshEnc, tok: tok, expiresAt: expiresAt}
}

// makeRoom drops the expired entries and, if none were, the one closest to
// expiry. Called with c.mu held.
func (c *tokenCache) makeRoom(now time.Time) {
	var (
		earliest    string
		earliestExp time.Time
	)
	for k, e := range c.entries {
		if !now.Before(e.expiresAt) {
			delete(c.entries, k)
			continue
		}
		if earliest == "" || e.expiresAt.Before(earliestExp) {
			earliest, earliestExp = k, e.expiresAt
		}
	}
	if len(c.entries) >= tokenCacheCap {
		delete(c.entries, earliest)
	}
}

// drop forgets the cached token for key.
func (c *tokenCache) drop(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, key)
}
