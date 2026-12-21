//go:build integration

package db_test

import (
	"context"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/db"
	"github.com/alexe0110/most-app/internal/platform/db/dbtest"
)

func TestIntakeLockExcludesSameBotAndEnv(t *testing.T) {
	tests := []struct {
		name          string
		bot, env      string
		wantExclusive bool
	}{
		{"same bot and env", "docs", "prod", true},
		{"other bot", "stickers", "prod", false},
		{"other env", "docs", "dev", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := dbtest.New(t)
			first := db.NewIntakeLock(pool, "docs", "prod")
			second := db.NewIntakeLock(pool, tt.bot, tt.env)
			t.Cleanup(func() {
				// t.Context is already cancelled during cleanup.
				require.NoError(t, first.Release(context.Background()))
				require.NoError(t, second.Release(context.Background()))
			})

			_, ok, err := first.TryAcquire(t.Context())
			require.NoError(t, err)
			require.True(t, ok)
			_, ok, err = second.TryAcquire(t.Context())
			require.NoError(t, err)
			require.Equal(t, !tt.wantExclusive, ok)
			if !tt.wantExclusive {
				return
			}

			require.NoError(t, first.Release(t.Context()))
			_, ok, err = second.TryAcquire(t.Context())
			require.NoError(t, err)
			require.True(t, ok, "a released lock goes to the next process")
		})
	}
}

func TestIntakeLockRefusesSecondAcquireInProcess(t *testing.T) {
	pool := dbtest.New(t)
	lock := db.NewIntakeLock(pool, "docs", "prod")
	t.Cleanup(func() { require.NoError(t, lock.Release(context.Background())) })

	_, ok, err := lock.TryAcquire(t.Context())
	require.NoError(t, err)
	require.True(t, ok)
	_, ok, err = lock.TryAcquire(t.Context())
	require.Error(t, err)
	require.False(t, ok)
}

func TestIntakeLockLostWhenSessionEnds(t *testing.T) {
	pool := dbtest.New(t)
	holder := db.NewIntakeLock(pool, "docs", "prod")
	t.Cleanup(func() { require.NoError(t, holder.Release(context.Background())) })
	next := db.NewIntakeLock(pool, "docs", "prod")
	t.Cleanup(func() { require.NoError(t, next.Release(context.Background())) })

	lost, ok, err := holder.TryAcquire(t.Context())
	require.NoError(t, err)
	require.True(t, ok)
	_, err = pool.Exec(t.Context(), `select pg_terminate_backend(pid) from pg_locks
		where locktype = 'advisory' and granted and database = (select oid from pg_database where datname = current_database())`)
	require.NoError(t, err)

	select {
	case <-lost:
	case <-time.After(15 * time.Second):
		t.Fatal("the supervisor did not notice the ended session")
	}
	require.NoError(t, holder.Release(t.Context()))
	_, ok, err = next.TryAcquire(t.Context())
	require.NoError(t, err)
	require.True(t, ok)
}

func TestIntakeLockReleaseFreesLock(t *testing.T) {
	tests := []struct {
		name      string
		hold      bool
		stallPing bool // Release comes while a ping waits for an answer
	}{
		{"without a held lock", false, false},
		{"held lock", true, false},
		{"during a ping", true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := dbtest.New(t)
			dialer := &stallDialer{dropped: make(chan struct{}, 1)}
			cfg := pool.Config()
			cfg.ConnConfig.DialFunc = dialer.dial
			lockPool, err := pgxpool.NewWithConfig(t.Context(), cfg)
			require.NoError(t, err)
			t.Cleanup(lockPool.Close)
			lock := db.NewIntakeLock(lockPool, "docs", "prod")
			t.Cleanup(func() { require.NoError(t, lock.Release(context.Background())) })
			next := db.NewIntakeLock(pool, "docs", "prod")
			t.Cleanup(func() { require.NoError(t, next.Release(context.Background())) })

			if tt.hold {
				_, ok, err := lock.TryAcquire(t.Context())
				require.NoError(t, err)
				require.True(t, ok)
			}
			if tt.stallPing {
				dialer.stall()
				select {
				case <-dialer.dropped:
				case <-time.After(15 * time.Second):
					t.Fatal("the supervisor sent no ping")
				}
			}

			require.NoError(t, lock.Release(t.Context()))
			require.NoError(t, lock.Release(t.Context()), "a second Release does nothing")
			// A closed socket ends the session on the server a moment later.
			require.Eventually(t, func() bool {
				_, ok, err := next.TryAcquire(t.Context())
				return err == nil && ok
			}, 10*time.Second, 50*time.Millisecond, "the released lock goes to the next process")
		})
	}
}

// stallDialer dials connections that can be stalled: a stalled connection
// swallows writes as a broken network would, so a query waits for an answer
// that never comes.
type stallDialer struct {
	mu      sync.Mutex
	conns   []*stallConn
	dropped chan struct{} // gets a signal when a write is swallowed
}

func (d *stallDialer) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	conn, err := (&net.Dialer{}).DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	c := &stallConn{Conn: conn, dropped: d.dropped}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.conns = append(d.conns, c)
	return c, nil
}

// stall breaks the connections dialed so far; later ones, such as the cancel
// request pgx sends when it gives a connection up, still work.
func (d *stallDialer) stall() {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, c := range d.conns {
		c.stalled.Store(true)
	}
}

type stallConn struct {
	net.Conn
	stalled atomic.Bool
	dropped chan<- struct{}
}

func (c *stallConn) Write(b []byte) (int, error) {
	if !c.stalled.Load() {
		return c.Conn.Write(b)
	}
	select {
	case c.dropped <- struct{}{}:
	default: // a signal is already pending
	}
	return len(b), nil
}
