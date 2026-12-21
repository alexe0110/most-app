package db

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIntakeKeySeparatesBotsAndEnvs(t *testing.T) {
	names := []struct{ bot, env string }{
		{"docs", "prod"}, {"docs", "dev"}, {"stickers", "prod"}, {"stickers", "dev"},
	}
	seen := map[int64]string{}
	for _, n := range names {
		key := intakeKey(n.bot, n.env)
		require.Equal(t, key, intakeKey(n.bot, n.env), "the key is stable across calls and processes")
		prev, dup := seen[key]
		require.False(t, dup, "%s/%s collides with %s", n.bot, n.env, prev)
		seen[key] = n.bot + "/" + n.env
	}
}
