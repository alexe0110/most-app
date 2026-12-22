package stickerbot_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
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

func TestAddStickerContinuesUserTitleLiterally(t *testing.T) {
	for _, title := range []string{"Отпуск 2024", "Агент 007", "Коты 2"} {
		t.Run(title, func(t *testing.T) {
			e := defaultEnv()
			ctx := t.Context()
			_, err := e.svc.StartNewPack(ctx, alice, title)
			require.NoError(t, err)
			first, err := e.svc.AddSticker(ctx, alice, "a", smile)
			require.NoError(t, err)
			require.Equal(t, title+" @"+bot, first.Pack.Title)
			e.sets.Fill(first.Pack.Name, stickerbot.MaxPackStickers-1)
			second, err := e.svc.AddSticker(ctx, alice, "b", smile)
			require.NoError(t, err)
			require.Equal(t, title+" 2 @"+bot, second.Pack.Title)
			e.sets.Fill(second.Pack.Name, stickerbot.MaxPackStickers-1)
			third, err := e.svc.AddSticker(ctx, alice, "c", smile)
			require.NoError(t, err)
			require.Equal(t, title+" 3 @"+bot, third.Pack.Title)
		})
	}
}

func TestContinuationSurvivesRestartAndRecreation(t *testing.T) {
	e := defaultEnv()
	ctx := t.Context()
	_, err := e.svc.StartNewPack(ctx, alice, "Агент 007")
	require.NoError(t, err)
	first, err := e.svc.AddSticker(ctx, alice, "a", smile)
	require.NoError(t, err)
	e.sets.Fill(first.Pack.Name, stickerbot.MaxPackStickers-1)
	second, err := e.svc.AddSticker(ctx, alice, "b", smile)
	require.NoError(t, err)
	restarted := stickerbot.NewService(stickerbot.Ports{
		Repo: e.repo, Files: stickerbottest.FakeFiles{}, Converter: stickerbottest.FakeConverter{W: 800, H: 600}, Sets: e.sets,
	}, bot, stickerbot.Titles{Stickers: "Мои стикеры"})
	require.NoError(t, e.sets.DeleteSet(ctx, second.Pack.Name))
	recreated, err := restarted.AddSticker(ctx, alice, "c", smile)
	require.NoError(t, err)
	require.Equal(t, "Агент 007 2 @"+bot, recreated.Pack.Title)
	e.sets.Fill(recreated.Pack.Name, stickerbot.MaxPackStickers-1)
	third, err := restarted.AddSticker(ctx, alice, "d", smile)
	require.NoError(t, err)
	require.Equal(t, "Агент 007 3 @"+bot, third.Pack.Title)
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
	require.Equal(t, []stickerbot.PackID{got.Pack.ID}, packIDs(e.repo.Live(alice.ID)), "the new pack replaced the old")
	require.True(t, got.Pack.Current)
	require.Zero(t, e.repo.Count("DeletePack"), "forgotten with storing the new pack, not before")
	require.Zero(t, e.sets.Count("Add"))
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
	boom, limited := errors.New("boom"), &stickerbot.RateLimitedError{RetryAfter: 5}
	tests := []struct {
		name  string
		emoji []string
		added int // stickers the user added before the failing one
		setup func(e *env)
		want  error
		after outcome
	}{
		{name: "no emoji", setup: func(*env) {}, want: stickerbot.ErrBadEmoji},
		{
			name: "bad emoji in telegram", emoji: smile,
			setup: func(e *env) { e.sets.Fail("Create", stickerbot.ErrBadEmoji) }, want: stickerbot.ErrBadEmoji,
		},
		{name: "upload fails", emoji: smile, setup: func(e *env) { e.sets.Fail("Upload", boom) }, want: boom},
		{name: "rate limited", emoji: smile, setup: func(e *env) { e.sets.Fail("Create", limited) }, want: limited},
		{
			name: "count not stored after telegram added", emoji: smile, added: 1,
			setup: func(e *env) { e.repo.Fail("SetPackCount", boom) },
			// The sticker counts as added: no retry adds it twice. The stored
			// count stays stale until the next change.
			after: outcome{sets: []int{2}, live: []int{1}, calls: map[string]int{"Add": 1}},
		},
		{
			name: "telegram added but the answer was lost: the set holds one more", emoji: smile, added: 1,
			setup: func(e *env) { e.sets.Lose("Add", context.DeadlineExceeded) },
			after: outcome{sets: []int{2}, live: []int{2}, calls: map[string]int{"Add": 1}},
		},
		{
			// As many stickers as before is no proof: the add may still land.
			name: "add timed out and the set holds as many as before", emoji: smile, added: 1,
			setup: func(e *env) { e.sets.Fail("Add", context.DeadlineExceeded) },
			want:  stickerbot.ErrUnconfirmed,
			after: outcome{sets: []int{1}, live: []int{1}, calls: map[string]int{"Add": 1}},
		},
		{
			name: "add rejected by telegram", emoji: smile, added: 1,
			setup: func(e *env) { e.sets.Fail("Add", stickerbot.ErrRejected) },
			want:  stickerbot.ErrRejected,
			after: outcome{sets: []int{1}, live: []int{1}, calls: map[string]int{"Add": 1, "Get": 2}},
		},
		{
			// The read before the add is a precaution: its failure neither
			// blocks the add nor makes it look unconfirmed.
			name: "set cannot be read before the add", emoji: smile, added: 1,
			setup: func(e *env) { e.sets.Fail("Get", limited) },
			after: outcome{sets: []int{2}, live: []int{2}, calls: map[string]int{"Add": 1}},
		},
		{
			name: "add lost its answer and the set cannot be read", emoji: smile, added: 1,
			setup: func(e *env) {
				e.sets.Lose("Add", context.DeadlineExceeded)
				e.sets.Fail("Get", boom)
			},
			want:  stickerbot.ErrUnconfirmed,
			after: outcome{sets: []int{2}, live: []int{1}, calls: map[string]int{"Add": 1}},
		},
		{
			name: "set gone and its successor not stored", emoji: smile, added: 1,
			setup: func(e *env) {
				delete(e.sets.Sets, e.sets.Names()[0]) // deleted in @Stickers
				e.repo.Fail("CreatePack", boom)
			},
			// The old pack stays current, so the next sticker tries again
			// with its title.
			want:  boom,
			after: outcome{live: []int{1}, calls: map[string]int{"Add": 0, "Create": 2}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := defaultEnv()
			e.addStickers(t, tt.added)
			tt.setup(e)

			_, err := e.svc.AddSticker(context.Background(), alice, "a", tt.emoji)

			require.ErrorIs(t, err, tt.want)
			requireOutcome(t, e, tt.after)
		})
	}
}

func TestAddStickerExpiresBeforeTheAdd(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	e.addStickers(t, 1)
	gate := e.sets.Block("Get")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errs := make(chan error, 1)
	go func() {
		_, err := e.svc.AddSticker(ctx, alice, "a", smile)
		errs <- err
	}()
	gate.RequireEntered(t)

	cancel()
	gate.Release()

	require.Error(t, stickerbottest.RequireReturn(t, errs))
	// The request expired before anything was sent: no add, no new set.
	requireOutcome(t, e, outcome{sets: []int{1}, live: []int{1}, calls: map[string]int{"Add": 0, "Create": 1}})
}

// addStickers adds n stickers for alice, as the user did before the test.
func (e *env) addStickers(t *testing.T, n int) {
	t.Helper()
	for range n {
		_, err := e.svc.AddSticker(context.Background(), alice, "before", smile)
		require.NoError(t, err)
	}
}

// outcome is what a user is left with after adding stickers.
type outcome struct {
	sets  []int          // stickers in each set in Telegram, smallest first
	live  []int          // stored count of each live pack, oldest first
	calls map[string]int // FakeSets calls by method so far, for the methods listed
}

func requireOutcome(t *testing.T, e *env, want outcome) {
	t.Helper()
	var live []int // nil when empty, like an outcome that lists none
	for _, p := range e.repo.Live(alice.ID) {
		live = append(live, p.Count)
	}
	require.Equal(t, want.sets, e.sets.Sizes(), "sets in Telegram")
	require.Equal(t, want.live, live, "stored counts of live packs")
	for method, n := range want.calls {
		require.Equal(t, n, e.sets.Count(method), "%s calls", method)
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
		if errors.Is(err, admission.ErrUserBusy) {
			_, err = e.svc.AddSticker(t.Context(), alice, "a", smile)
		}
		require.NoError(t, err)
	}
	live := e.repo.Live(alice.ID)
	require.Len(t, live, 1)
	require.Equal(t, 8, live[0].Count)
}

func packIDs(ps []stickerbot.Pack) []stickerbot.PackID {
	out := make([]stickerbot.PackID, len(ps))
	for i, p := range ps {
		out[i] = p.ID
	}
	return out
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
