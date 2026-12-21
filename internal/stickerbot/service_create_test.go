package stickerbot_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

func TestCreatePackSettlesTelegramAndTheStore(t *testing.T) {
	t.Parallel()
	boom, limited := errors.New("boom"), &stickerbot.RateLimitedError{RetryAfter: 5}
	tests := []struct {
		name  string
		setup func(e *env)
		want  error
		after outcome
	}{
		{
			name:  "telegram rejected the set",
			setup: func(e *env) { e.sets.Fail("Create", stickerbot.ErrRejected) },
			want:  stickerbot.ErrRejected,
			after: outcome{calls: map[string]int{"Create": 1, "Get": 0}},
		},
		{
			name:  "telegram created but the answer was lost: the set is found by its name",
			setup: func(e *env) { e.sets.Lose("Create", context.DeadlineExceeded) },
			after: outcome{sets: []int{1}, live: []int{1}, calls: map[string]int{"Create": 1, "DeleteSet": 0}},
		},
		{
			// No set is no proof: the request may still land in Telegram.
			name:  "create timed out and no set is found",
			setup: func(e *env) { e.sets.Fail("Create", context.DeadlineExceeded) },
			want:  stickerbot.ErrSetUnconfirmed,
			after: outcome{calls: map[string]int{"Create": 1, "Get": 1, "DeleteSet": 0}},
		},
		{
			name: "create lost its answer and the set cannot be read",
			setup: func(e *env) {
				e.sets.Lose("Create", context.DeadlineExceeded)
				e.sets.Fail("Get", boom)
			},
			want:  stickerbot.ErrSetUnconfirmed,
			after: outcome{sets: []int{1}, calls: map[string]int{"Create": 1, "DeleteSet": 0}},
		},
		{
			name:  "pack stored but the answer was lost: it is found, nothing is dropped",
			setup: func(e *env) { e.repo.Lose("CreatePack", boom) },
			after: outcome{sets: []int{1}, live: []int{1}, calls: map[string]int{"DeleteSet": 0}},
		},
		{
			name:  "pack not stored after telegram created: the set is dropped",
			setup: func(e *env) { e.repo.Fail("CreatePack", boom) },
			want:  boom,
			after: outcome{calls: map[string]int{"Create": 1, "DeleteSet": 1}},
		},
		{
			name: "pack not stored and cannot be looked up: the set is kept",
			setup: func(e *env) {
				e.repo.Fail("CreatePack", boom)
				e.repo.Fail("PackByName", boom)
			},
			want:  stickerbot.ErrSetUnconfirmed,
			after: outcome{sets: []int{1}, calls: map[string]int{"DeleteSet": 0}},
		},
		{
			name: "pack not stored and the cleanup fails",
			setup: func(e *env) {
				e.repo.Fail("CreatePack", boom)
				e.sets.Fail("DeleteSet", errors.New("cleanup failed"))
			},
			want:  stickerbot.ErrOrphanSet,
			after: outcome{sets: []int{1}, calls: map[string]int{"DeleteSet": 1}},
		},
		{
			name: "pack not stored and the cleanup is rate limited",
			setup: func(e *env) {
				e.repo.Fail("CreatePack", boom)
				e.sets.Fail("DeleteSet", limited)
			},
			want:  stickerbot.ErrOrphanSet,
			after: outcome{sets: []int{1}, calls: map[string]int{"DeleteSet": 1}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := defaultEnv()
			tt.setup(e)

			got, err := e.svc.AddSticker(context.Background(), alice, "a", smile)

			require.ErrorIs(t, err, tt.want)
			requireOutcome(t, e, tt.after)
			if tt.want != nil {
				var rl *stickerbot.RateLimitedError
				require.False(t, errors.As(err, &rl), "a failed cleanup is not the user's rate limit")
				return
			}
			require.True(t, got.Pack.Current)
			set := e.sets.Set(got.Pack.Name)
			require.Equal(t, set.Stickers[len(set.Stickers)-1].FileID, got.StickerFileID, "the new sticker is shown")
		})
	}
}

func TestAddStickerKeepsAnUnconfirmedSet(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	e.sets.Lose("Create", context.DeadlineExceeded)
	gate := e.sets.Block("Get")
	errs := make(chan error, 1)
	go func() {
		_, err := e.svc.AddSticker(context.Background(), alice, "a", smile)
		errs <- err
	}()
	gate.RequireEntered(t)

	e.sets.Fill(e.sets.Names()[0], 1) // the set changed before the bot read it back
	gate.Release()

	require.ErrorIs(t, stickerbottest.RequireReturn(t, errs), stickerbot.ErrSetUnconfirmed)
	requireOutcome(t, e, outcome{sets: []int{2}, calls: map[string]int{"Create": 1, "DeleteSet": 0}})
}

func TestAddStickerExpiresWhilePackIsStored(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	gate := e.repo.Block("CreatePack")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errs := make(chan error, 1)
	go func() {
		_, err := e.svc.AddSticker(ctx, alice, "a", smile)
		errs <- err
	}()
	deadline := gate.RequireEntered(t)
	require.False(t, deadline.IsZero(), "the store has a deadline of its own")

	cancel()
	gate.Release()

	// The set exists, so the store outlives the expired request: the pack
	// is kept and nothing is dropped.
	require.NoError(t, stickerbottest.RequireReturn(t, errs))
	requireOutcome(t, e, outcome{sets: []int{1}, live: []int{1}, calls: map[string]int{"DeleteSet": 0}})
}

func TestAddStickerRetriesTakenName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		taken int
		ok    bool
	}{{2, true}, {3, false}}
	for _, tt := range tests {
		e := defaultEnv()
		e.sets.TakeNext = tt.taken
		got, err := e.svc.AddSticker(context.Background(), alice, "a", smile)
		if !tt.ok {
			require.ErrorIs(t, err, stickerbot.ErrNameTaken)
			continue
		}
		require.NoError(t, err)
		require.True(t, got.NewPack)
		require.Equal(t, 3, e.sets.Count("Create"))
	}
}
