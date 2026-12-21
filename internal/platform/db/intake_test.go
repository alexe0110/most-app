package db

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pressly/goose/v3/lock"
	"github.com/stretchr/testify/require"
)

func TestIntakeKeySeparatesBotsAndEnvs(t *testing.T) {
	names := []struct{ bot, env string }{
		{"docs", "prod"}, {"docs", "dev"}, {"stickers", "prod"}, {"stickers", "dev"},
	}
	require.NotEqual(t, lock.DefaultLockID, migrationLockID)
	seen := map[int64]string{lock.DefaultLockID: "goose migrations", migrationLockID: "full migrations"}
	for _, n := range names {
		key := intakeKey(n.bot, n.env)
		require.Equal(t, key, intakeKey(n.bot, n.env), "the key is stable across calls and processes")
		prev, dup := seen[key]
		require.False(t, dup, "%s/%s collides with %s", n.bot, n.env, prev)
		seen[key] = n.bot + "/" + n.env
	}
}

func TestCloseBudgetStaysWithinCallerBudget(t *testing.T) {
	tests := []struct {
		name     string
		timeout  time.Duration // zero: no deadline
		cancel   bool
		wantLeft time.Duration
	}{
		{"no deadline", 0, false, intakeCloseTimeout},
		{"more than the cap left", time.Minute, false, intakeCloseTimeout},
		{"less than the cap left", 2 * time.Second, false, 2 * time.Second},
		{"almost nothing left", time.Millisecond, false, intakeCloseMinTimeout},
		{"cancelled", 0, true, intakeCloseMinTimeout},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if tt.timeout > 0 {
					ctx, cancel = context.WithTimeout(ctx, tt.timeout)
					defer cancel()
				}
				if tt.cancel {
					cancel()
				}
				require.Equal(t, tt.wantLeft, closeBudget(ctx))
			})
		})
	}
}
