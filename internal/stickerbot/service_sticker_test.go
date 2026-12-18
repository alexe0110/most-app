package stickerbot_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

var smile = []string{"🙂"}

func TestAddStickerStartsFirstPack(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	ctx := context.Background()

	got, err := e.svc.AddSticker(ctx, alice, "photo-1", smile)
	require.NoError(t, err)
	require.True(t, got.NewPack)
	require.Equal(t, "Мои стикеры @"+bot, got.Pack.Title)
	require.True(t, strings.HasSuffix(got.Pack.Name, "_by_"+bot))
	require.True(t, got.Pack.Current)
	require.NotEmpty(t, got.StickerFileID)
	require.Len(t, e.sets.Set(got.Pack.Name).Stickers, 1)

	got2, err := e.svc.AddSticker(ctx, alice, "photo-2", []string{"🔥", "😀"})
	require.NoError(t, err)
	require.False(t, got2.NewPack)
	require.Equal(t, got.Pack.ID, got2.Pack.ID)
	require.Equal(t, 2, got2.Pack.Count)
	require.Equal(t, [][]string{smile, {"🔥", "😀"}}, e.sets.Set(got.Pack.Name).Emoji)
}

func TestAddStickerFullPackContinuesNumbered(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	ctx := context.Background()
	first, err := e.svc.AddSticker(ctx, alice, "a", smile)
	require.NoError(t, err)
	e.sets.Fill(first.Pack.Name, stickerbot.MaxPackStickers-1)

	second, err := e.svc.AddSticker(ctx, alice, "b", smile)
	require.NoError(t, err)
	require.True(t, second.NewPack)
	require.Equal(t, "Мои стикеры 2 @"+bot, second.Pack.Title)
	require.NotEqual(t, first.Pack.Name, second.Pack.Name)

	e.sets.Fill(second.Pack.Name, stickerbot.MaxPackStickers-1)
	third, err := e.svc.AddSticker(ctx, alice, "c", smile)
	require.NoError(t, err)
	require.Equal(t, "Мои стикеры 3 @"+bot, third.Pack.Title)

	live := e.repo.Live(alice.ID)
	require.Len(t, live, 3)
	require.Equal(t, 1, countCurrent(live))
}

func TestAddStickerDeletedSetIsRecreated(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	ctx := context.Background()
	first, err := e.svc.AddSticker(ctx, alice, "a", smile)
	require.NoError(t, err)
	require.NoError(t, e.sets.DeleteSet(ctx, first.Pack.Name)) // deleted in @Stickers

	got, err := e.svc.AddSticker(ctx, alice, "b", smile)
	require.NoError(t, err)
	require.True(t, got.NewPack)
	require.Equal(t, first.Pack.Title, got.Pack.Title)
	require.Len(t, e.repo.Live(alice.ID), 1)
}

func TestAddStickerUsesPendingTitle(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	ctx := context.Background()
	first, err := e.svc.AddSticker(ctx, alice, "a", smile)
	require.NoError(t, err)
	_, err = e.svc.StartNewPack(ctx, alice, "Коты")
	require.NoError(t, err)

	got, err := e.svc.AddSticker(ctx, alice, "b", smile)
	require.NoError(t, err)
	require.True(t, got.NewPack)
	require.Equal(t, "Коты @"+bot, got.Pack.Title)

	// The title is used once: the next sticker goes to the same pack.
	next, err := e.svc.AddSticker(ctx, alice, "c", smile)
	require.NoError(t, err)
	require.Equal(t, got.Pack.ID, next.Pack.ID)
	require.NotEqual(t, first.Pack.ID, next.Pack.ID)
}

func TestAddStickerProTitleHasNoSuffix(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	ctx := context.Background()
	_, err := e.svc.CompletePayment(ctx, proPayment(alice, "ch-1"))
	require.NoError(t, err)
	long := strings.Repeat("я", stickerbot.MaxTitleLen)
	_, err = e.svc.StartNewPack(ctx, alice, long)
	require.NoError(t, err)

	got, err := e.svc.AddSticker(ctx, alice, "a", smile)
	require.NoError(t, err)
	require.Equal(t, long, got.Pack.Title)
}

func TestAddStickerFreeLongTitleIsCut(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	ctx := context.Background()
	_, err := e.svc.StartNewPack(ctx, alice, strings.Repeat("я", stickerbot.MaxTitleLen))
	require.NoError(t, err)
	got, err := e.svc.AddSticker(ctx, alice, "a", smile)
	require.NoError(t, err)
	require.Len(t, []rune(got.Pack.Title), stickerbot.MaxTitleLen)
	require.True(t, strings.HasSuffix(got.Pack.Title, " @"+bot))

	e.sets.Fill(got.Pack.Name, stickerbot.MaxPackStickers-1)
	next, err := e.svc.AddSticker(ctx, alice, "b", smile)
	require.NoError(t, err)
	require.Len(t, []rune(next.Pack.Title), stickerbot.MaxTitleLen)
	require.True(t, strings.HasSuffix(next.Pack.Title, "я 2 @"+bot), "the counter survives the cut: %q", next.Pack.Title)
}

func TestAddStickerFailures(t *testing.T) {
	t.Parallel()
	boom, cleanup := errors.New("boom"), errors.New("cleanup failed")
	tests := []struct {
		name  string
		emoji []string
		added int // stickers the user added before the failing one
		setup func(e *env)
		want  error
		after outcome
		// clear, if set, removes the failure; the same sticker is then added
		// again and the user is left with retried.
		clear   func(e *env)
		retried outcome
	}{
		{name: "no emoji", setup: func(*env) {}, want: stickerbot.ErrBadEmoji},
		{
			name: "bad emoji in telegram", emoji: smile,
			setup: func(e *env) { e.sets.Fail("Create", stickerbot.ErrBadEmoji) }, want: stickerbot.ErrBadEmoji,
		},
		{name: "upload fails", emoji: smile, setup: func(e *env) { e.sets.Fail("Upload", boom) }, want: boom},
		{
			name: "rate limited", emoji: smile,
			setup: func(e *env) { e.sets.Fail("Create", &stickerbot.RateLimitedError{RetryAfter: 5}) },
			want:  &stickerbot.RateLimitedError{},
		},
		{
			name: "count not stored after telegram added", emoji: smile, added: 1,
			setup: func(e *env) { e.repo.Fail("SetPackCount", boom) },
			// TODO(#172): the sticker counts as added: no error and a count of 2,
			// so no retry adds it twice.
			want:  boom,
			after: outcome{sets: []int{2}, live: []int{1}, calls: map[string]int{"Add": 1}},
		},
		{
			name: "pack not stored after telegram created", emoji: smile,
			setup: func(e *env) { e.repo.Fail("CreatePack", boom) },
			want:  boom,
			after: outcome{calls: map[string]int{"Create": 1, "DeleteSet": 1}},
		},
		{
			name: "pack not stored and the cleanup fails", emoji: smile,
			setup: func(e *env) {
				e.repo.Fail("CreatePack", boom)
				e.sets.Fail("DeleteSet", cleanup)
			},
			// TODO(#172): the unresolved cleanup is exposed, not only logged:
			// the error reports the orphan set.
			want:  boom,
			after: outcome{sets: []int{1}, calls: map[string]int{"DeleteSet": 1}},
		},
		{
			name: "telegram created but the answer was lost", emoji: smile,
			setup: func(e *env) { e.sets.Lose("Create", context.DeadlineExceeded) },
			want:  context.DeadlineExceeded,
			after: outcome{sets: []int{1}, calls: map[string]int{"Create": 1}},
			clear: func(e *env) { e.sets.Lose("Create", nil) },
			// TODO(#172): the retry picks up the first set by its name: one set.
			retried: outcome{sets: []int{1, 1}, live: []int{1}, calls: map[string]int{"Create": 2}},
		},
		{
			name: "telegram added but the answer was lost", emoji: smile, added: 1,
			setup: func(e *env) { e.sets.Lose("Add", context.DeadlineExceeded) },
			want:  context.DeadlineExceeded,
			after: outcome{sets: []int{2}, live: []int{1}, calls: map[string]int{"Add": 1}},
			clear: func(e *env) { e.sets.Lose("Add", nil) },
			// TODO(#172): the retry does not add the sticker again: the set
			// holds 2, Add is called once.
			retried: outcome{sets: []int{3}, live: []int{3}, calls: map[string]int{"Add": 2}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := defaultEnv()
			ctx := context.Background()
			for range tt.added {
				_, err := e.svc.AddSticker(ctx, alice, "before", smile)
				require.NoError(t, err)
			}
			tt.setup(e)

			_, err := e.svc.AddSticker(ctx, alice, "a", tt.emoji)

			var rl *stickerbot.RateLimitedError
			if errors.As(tt.want, &rl) {
				require.ErrorAs(t, err, &rl)
			} else {
				require.ErrorIs(t, err, tt.want)
			}
			requireOutcome(t, e, tt.after)
			if tt.clear == nil {
				return
			}
			tt.clear(e)
			_, err = e.svc.AddSticker(ctx, alice, "a", tt.emoji)
			require.NoError(t, err)
			requireOutcome(t, e, tt.retried)
		})
	}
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
	select {
	case <-gate.Entered():
	case <-time.After(hangGuard):
		require.FailNow(t, "the pack was never stored")
	}

	cancel()

	select {
	case err := <-errs:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(hangGuard):
		require.FailNow(t, "AddSticker did not return")
	}
	// The cleanup runs on the expired request, so Telegram never gets it.
	// TODO(#172): the cleanup runs on its own bounded context: no set is left.
	requireOutcome(t, e, outcome{sets: []int{1}, calls: map[string]int{"DeleteSet": 1}})
}

// outcome is what a user is left with after adding stickers.
type outcome struct {
	sets  []int          // stickers in each set in Telegram, smallest first
	live  []int          // stored count of each live pack, oldest first
	calls map[string]int // FakeSets calls by method so far, for the methods listed
}

func requireOutcome(t *testing.T, e *env, want outcome) {
	t.Helper()
	var sets, live []int // nil when empty, like an outcome that lists none
	for name := range e.sets.Sets {
		sets = append(sets, len(e.sets.Set(name).Stickers))
	}
	slices.Sort(sets)
	for _, p := range e.repo.Live(alice.ID) {
		live = append(live, p.Count)
	}
	require.Equal(t, want.sets, sets, "sets in Telegram")
	require.Equal(t, want.live, live, "stored counts of live packs")
	for method, n := range want.calls {
		require.Equal(t, n, e.sets.Count(method), "%s calls", method)
	}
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

func TestConcurrentStickersShareOnePack(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	errs := make(chan error, 8)
	parallel(8, func(int) {
		_, err := e.svc.AddSticker(context.Background(), alice, "a", smile)
		errs <- err
	})
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	live := e.repo.Live(alice.ID)
	require.Len(t, live, 1)
	require.Equal(t, 8, live[0].Count)
}

func TestDeleteSticker(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	ctx := context.Background()
	a, err := e.svc.AddSticker(ctx, alice, "a", smile)
	require.NoError(t, err)
	b, err := e.svc.AddSticker(ctx, alice, "b", smile)
	require.NoError(t, err)

	stranger := stickerbot.User{ID: "user-2", TgID: 202}
	_, err = e.svc.DeleteSticker(ctx, stranger, a.Pack.Name, a.StickerFileID)
	require.ErrorIs(t, err, stickerbot.ErrNotFound)

	p, err := e.svc.DeleteSticker(ctx, alice, a.Pack.Name, b.StickerFileID)
	require.NoError(t, err)
	require.Equal(t, 1, p.Count)

	_, err = e.svc.DeleteSticker(ctx, alice, a.Pack.Name, b.StickerFileID)
	require.ErrorIs(t, err, stickerbot.ErrStickerGone)

	p, err = e.svc.DeleteSticker(ctx, alice, a.Pack.Name, a.StickerFileID)
	require.NoError(t, err)
	require.Zero(t, p.Count)
	require.Empty(t, e.repo.Live(alice.ID), "an emptied set is gone in Telegram")
}

func countCurrent(ps []stickerbot.Pack) int {
	n := 0
	for _, p := range ps {
		if p.Current {
			n++
		}
	}
	return n
}
