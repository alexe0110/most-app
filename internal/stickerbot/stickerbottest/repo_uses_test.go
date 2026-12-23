package stickerbottest_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

// The fake lists stale attempts as Postgres does: by time and then by id,
// whatever order they were recorded in.
func TestFakeRepoStaleUses(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	repo := stickerbottest.NewFakeRepo(func() time.Time { return start })
	reserve := func(id stickerbot.UseID, at time.Time) error {
		return repo.ReserveUse(t.Context(), stickerbot.NewUse{ID: id, User: "u", Shown: stickerbot.UseFree, Set: string(id), At: at})
	}
	require.ErrorIs(t, reserve("a", start), stickerbot.ErrNotFound, "there is no such user")
	repo.TgUsers["u"] = 7
	require.NoError(t, reserve("a", start.Add(time.Second)))
	require.NoError(t, reserve("c", start))
	require.NoError(t, reserve("b", start))

	tests := []struct {
		name  string
		after stickerbot.StaleUse
		limit int
		want  []stickerbot.UseID
	}{
		{"from the start", stickerbot.StaleUse{}, 10, []stickerbot.UseID{"b", "c", "a"}},
		{"a full page", stickerbot.StaleUse{}, 1, []stickerbot.UseID{"b"}},
		{"the next page, made at the same time", stickerbot.StaleUse{ID: "b", At: start}, 1, []stickerbot.UseID{"c"}},
		{"the rest", stickerbot.StaleUse{ID: "c", At: start}, 10, []stickerbot.UseID{"a"}},
		{"nothing after the last", stickerbot.StaleUse{ID: "a", At: start.Add(time.Second)}, 10, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uses, err := repo.StaleUses(t.Context(), start.Add(time.Minute), tt.after, tt.limit)
			require.NoError(t, err)
			var ids []stickerbot.UseID
			for _, u := range uses {
				ids = append(ids, u.ID)
			}
			require.Equal(t, tt.want, ids)
		})
	}
}
