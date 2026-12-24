package stickerbot_test

import (
	"context"
	"errors"
	"strings"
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

			got, err := e.svc.AddSticker(context.Background(), alice, pic("a"), smile)

			require.ErrorIs(t, err, tt.want)
			requireOutcome(t, e, tt.after)
			if tt.want != nil {
				var rl *stickerbot.RateLimitedError
				require.False(t, errors.As(err, &rl), "a failed cleanup is not the user's rate limit")
				return
			}
			require.True(t, got.Pack.Current)
			set := e.sets.Set(got.Pack.Name)
			require.Equal(t, set.Stickers, []stickerbot.SetSticker{got.Sticker}, "the only sticker of a new pack")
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
		_, err := e.svc.AddSticker(context.Background(), alice, pic("a"), smile)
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
		_, err := e.svc.AddSticker(ctx, alice, pic("a"), smile)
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
		got, err := e.svc.AddSticker(context.Background(), alice, pic("a"), smile)
		if !tt.ok {
			require.ErrorIs(t, err, stickerbot.ErrNameTaken)
			continue
		}
		require.NoError(t, err)
		require.True(t, got.NewPack)
		require.Equal(t, 3, e.sets.Count("Create"))
	}
}

// The number at the end of a continuation's title grows only while another pack
// of the user proves the bot put it there.
func TestContinuationNumber(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("я", stickerbot.MaxTitleLen)
	tests := []struct {
		name  string
		title string // of the first pack
		// chain is how many packs were filled up after the first one.
		chain int
		setup func(t *testing.T, e *env)
		want  string // the next pack's title without the bot's name
	}{
		{name: "second", title: "Коты", want: "Коты 2"},
		{name: "third", title: "Коты", chain: 1, want: "Коты 3"},
		{name: "fourth", title: "Коты", chain: 2, want: "Коты 4"},
		{name: "a number of the user's", title: "Агент 7", want: "Агент 7 2"},
		{name: "after a number of the user's", title: "Агент 7", chain: 1, want: "Агент 7 3"},
		{name: "renamed to end with a year", title: "Коты", chain: 1, setup: renameCurrent("Отпуск 2024"), want: "Отпуск 2024 2"},
		{name: "renamed to end with a leading zero", title: "Агент 6", chain: 1, setup: renameCurrent("Агент 07"), want: "Агент 07 2"},
		{name: "renamed without a number", title: "Коты", chain: 1, setup: renameCurrent("Псы"), want: "Псы 2"},
		{name: "renamed to the next number", title: "Коты", chain: 2, setup: renameCurrent("Коты 7"), want: "Коты 7 2"},
		// A known limit: with its new title the first pack no longer proves that
		// the number is the bot's.
		{name: "first pack renamed", title: "Коты", chain: 1, setup: renameOldest("Псы"), want: "Коты 2 2"},
		{name: "first pack deleted", title: "Коты", chain: 1, setup: deleteOldest, want: "Коты 3"},
		{name: "a trimmed title", title: long, chain: 1, want: strings.Repeat("я", 43) + " 3"},
		{name: "a trimmed title grows a digit", title: long, chain: 9, want: strings.Repeat("я", 42) + " 11"},
		{name: "a trimmed title that ends with a number", title: strings.Repeat("я", 59) + " 2024", chain: 1, want: strings.Repeat("я", 38) + " 2024 3"},
		{
			name: "trimmed, then renamed the same with Pro", title: long, chain: 1,
			setup: func(t *testing.T, e *env) {
				e.setPro(true)
				renameCurrent(strings.Repeat("я", 43)+" 2")(t, e)
				e.setPro(false)
			},
			want: strings.Repeat("я", 43) + " 3",
		},
		{
			name: "another user has the predecessor", title: "Коты", chain: 1,
			setup: func(t *testing.T, e *env) {
				renameCurrent("Псы 2")(t, e)
				_, err := e.repo.CreatePack(t.Context(), stickerbot.NewPack{
					User: stranger.ID, Kind: stickerbot.KindStickers, Name: "x", Title: "Псы", Count: 1,
				})
				require.NoError(t, err)
			},
			want: "Псы 2 2",
		},
		{
			name: "a mosaic has the predecessor's title", title: "Коты", chain: 1,
			setup: func(t *testing.T, e *env) {
				renameCurrent("Псы 2")(t, e)
				_, err := e.repo.CreatePack(t.Context(), stickerbot.NewPack{
					User: alice.ID, Kind: stickerbot.KindMosaic, Name: "x", Title: "Псы", Count: 1,
				})
				require.NoError(t, err)
			},
			want: "Псы 2 2",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := defaultEnv()
			e.namedPack(t, tt.title)
			for range tt.chain {
				e.fillCurrent(t)
				e.addStickers(t, 1)
			}
			if tt.setup != nil {
				tt.setup(t, e)
			}
			e.fillCurrent(t)

			got, err := e.svc.AddSticker(t.Context(), alice, pic("a"), smile)

			require.NoError(t, err)
			require.True(t, got.NewPack)
			require.Equal(t, tt.want+attribution, got.Pack.Title)
		})
	}
}

func TestContinuationNumberUnknown(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	e.namedPack(t, "Коты")
	e.fillCurrent(t)
	e.addStickers(t, 1)
	e.fillCurrent(t)
	boom := errors.New("boom")
	e.repo.Fail("OtherStickerTitles", boom)

	_, err := e.svc.AddSticker(t.Context(), alice, pic("a"), smile)

	require.ErrorIs(t, err, boom)
	require.Equal(t, 2, e.sets.Count("Create"), "no pack is made under a guessed title")
}

func (e *env) current(t *testing.T) stickerbot.Pack {
	t.Helper()
	p, err := e.repo.CurrentPack(t.Context(), alice.ID)
	require.NoError(t, err)
	return p
}

// fillCurrent leaves no room in alice's current pack.
func (e *env) fillCurrent(t *testing.T) {
	t.Helper()
	name := e.current(t).Name
	e.sets.Fill(name, stickerbot.MaxPackStickers-len(e.sets.Set(name).Stickers))
}

func renameCurrent(title string) func(*testing.T, *env) {
	return func(t *testing.T, e *env) { e.rename(t, e.current(t), title) }
}

func renameOldest(title string) func(*testing.T, *env) {
	return func(t *testing.T, e *env) { e.rename(t, e.repo.Live(alice.ID)[0], title) }
}

func (e *env) rename(t *testing.T, p stickerbot.Pack, title string) {
	t.Helper()
	pr, err := e.svc.PreviewRename(t.Context(), alice, p.ID, p.Title, title)
	require.NoError(t, err)
	_, err = e.svc.Rename(t.Context(), alice, pr.Rename)
	require.NoError(t, err)
}

func deleteOldest(t *testing.T, e *env) {
	_, err := e.svc.DeletePack(t.Context(), alice, e.repo.Live(alice.ID)[0].ID)
	require.NoError(t, err)
}
