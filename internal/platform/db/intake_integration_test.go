//go:build integration

package db_test

import (
	"context"
	"testing"
	"time"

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
