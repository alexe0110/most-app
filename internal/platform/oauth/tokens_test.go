package oauth

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

func tokenExpiring(at time.Time) *oauth2.Token {
	return &oauth2.Token{AccessToken: "at", Expiry: at}
}

func TestTokenCache_get(t *testing.T) {
	now := time.Now()
	enc := []byte("enc-1")
	tests := []struct {
		name   string
		tok    *oauth2.Token
		getEnc []byte
		getAt  time.Time
		want   bool
	}{
		{"live token", tokenExpiring(now.Add(time.Hour)), enc, now, true},
		{"expired at the leeway", tokenExpiring(now.Add(time.Hour)), enc, now.Add(time.Hour - tokenExpiryLeeway), false},
		{"another refresh token", tokenExpiring(now.Add(time.Hour)), []byte("enc-2"), now, false},
		{"no expiry is not cached", &oauth2.Token{AccessToken: "at"}, enc, now, false},
		{"inside the leeway is not cached", tokenExpiring(now.Add(30 * time.Second)), enc, now, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newTokenCache()
			c.put("k", enc, tt.tok, now)

			got, ok := c.get("k", tt.getEnc, tt.getAt)

			require.Equal(t, tt.want, ok)
			if tt.want {
				require.Same(t, tt.tok, got)
			}
		})
	}
}

func TestTokenCache_sizeCap(t *testing.T) {
	now := time.Now()
	tests := []struct {
		name      string
		expired   int // entries already past expiry when the cap is hit
		wantGone  []string
		wantStays []string
	}{
		{"evicts the one closest to expiry", 0, []string{"k0"}, []string{"k1", "new"}},
		{"purges the expired first", 3, []string{"k0", "k1", "k2"}, []string{"k3", "new"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newTokenCache()
			// k0 expires first, then k1, ...; the first tt.expired are already dead
			// at the time "new" is put.
			for i := range tokenCacheCap {
				exp := now.Add(2*tokenExpiryLeeway + time.Duration(i)*time.Second)
				c.put("k"+strconv.Itoa(i), []byte("e"), tokenExpiring(exp), now)
			}
			putAt := now.Add(tokenExpiryLeeway + time.Duration(tt.expired)*time.Second - time.Second/2)

			c.put("new", []byte("e"), tokenExpiring(putAt.Add(time.Hour)), putAt)

			require.LessOrEqual(t, len(c.entries), tokenCacheCap)
			for _, k := range tt.wantGone {
				_, ok := c.entries[k]
				require.False(t, ok, "%s must be gone", k)
			}
			for _, k := range tt.wantStays {
				_, ok := c.entries[k]
				require.True(t, ok, "%s must stay", k)
			}
		})
	}
}

func TestTokenCache_forgetOnlyTheRejected(t *testing.T) {
	c := newTokenCache()
	tok := tokenExpiring(time.Now().Add(time.Hour))
	c.put("k", []byte("e"), tok, time.Now())

	c.forget("k", "older-token")
	c.forget("other", tok.AccessToken)
	require.Len(t, c.entries, 1)

	c.forget("k", tok.AccessToken)
	require.Empty(t, c.entries)
}

func TestTokenCache_drop(t *testing.T) {
	c := newTokenCache()
	c.put("k", []byte("e"), tokenExpiring(time.Now().Add(time.Hour)), time.Now())

	c.drop("k")

	require.Empty(t, c.entries)
}

func TestTokenCache_lockIsPerKeyAndReleased(t *testing.T) {
	c := newTokenCache()
	unlockA, err := c.lock(t.Context(), "a")
	require.NoError(t, err)

	// Another key is not blocked by "a".
	unlockB, err := c.lock(t.Context(), "b")
	require.NoError(t, err)
	unlockB()

	// A second holder of "a" waits for the first.
	var wg sync.WaitGroup
	acquired := make(chan struct{})
	wg.Go(func() {
		unlock, err := c.lock(t.Context(), "a")
		assert.NoError(t, err)
		close(acquired)
		unlock()
	})
	select {
	case <-acquired:
		t.Fatal("the second holder got the lock while the first held it")
	case <-time.After(20 * time.Millisecond):
	}
	unlockA()
	wg.Wait()

	require.Empty(t, c.locks, "the map empties with the last unlock")
}

func TestTokenCache_lockGivesUpWithCtx(t *testing.T) {
	c := newTokenCache()
	unlock, err := c.lock(t.Context(), "a")
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	_, err = c.lock(ctx, "a")
	require.ErrorIs(t, err, context.DeadlineExceeded)

	unlock()
	require.Empty(t, c.locks, "a waiter that gave up leaves no reference behind")
}
