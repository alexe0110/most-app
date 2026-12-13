package stickerbot_test

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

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
	boom := errors.New("boom")
	tests := []struct {
		name  string
		emoji []string
		setup func(e *env)
		want  error
	}{
		{"no emoji", nil, func(*env) {}, stickerbot.ErrBadEmoji},
		{"bad emoji in telegram", smile, func(e *env) { e.sets.Err["Create"] = stickerbot.ErrBadEmoji }, stickerbot.ErrBadEmoji},
		{"upload fails", smile, func(e *env) { e.sets.Err["Upload"] = boom }, boom},
		{"rate limited", smile, func(e *env) {
			e.sets.Err["Create"] = &stickerbot.RateLimitedError{RetryAfter: 5}
		}, &stickerbot.RateLimitedError{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := defaultEnv()
			tt.setup(e)
			_, err := e.svc.AddSticker(context.Background(), alice, "a", tt.emoji)
			var rl *stickerbot.RateLimitedError
			if errors.As(tt.want, &rl) {
				require.ErrorAs(t, err, &rl)
			} else {
				require.ErrorIs(t, err, tt.want)
			}
			require.Empty(t, e.repo.Live(alice.ID))
		})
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
		require.Equal(t, 3, e.sets.Calls["Create"])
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

// gatedFiles holds every download until open is closed and records how many
// were in progress at once.
type gatedFiles struct {
	arrived chan struct{}
	open    chan struct{}

	mu     sync.Mutex
	inside int
	peak   int
}

func (f *gatedFiles) Download(ctx context.Context, fileID string) ([]byte, error) {
	f.mu.Lock()
	f.inside++
	f.peak = max(f.peak, f.inside)
	f.mu.Unlock()
	f.arrived <- struct{}{}
	select {
	case <-f.open:
	case <-ctx.Done():
	}
	f.mu.Lock()
	f.inside--
	f.mu.Unlock()
	return []byte(fileID), ctx.Err()
}

func TestImagesInMemoryAreBounded(t *testing.T) {
	t.Parallel()
	const users = stickerbot.MaxImageJobs * 3
	files := &gatedFiles{arrived: make(chan struct{}, users), open: make(chan struct{})}
	repo := stickerbottest.NewFakeRepo(time.Now)
	svc := stickerbot.NewService(stickerbot.Ports{
		Repo: repo, Files: files, Converter: stickerbottest.FakeConverter{W: 800, H: 600},
		Sets: stickerbottest.NewFakeSets(), Payments: &stickerbottest.FakePayments{},
	}, "@"+bot, stickerbot.Titles{Stickers: "Мои стикеры", Mosaic: "Мозаика"})

	errs := make(chan error, users)
	var wg sync.WaitGroup
	for i := range users {
		wg.Go(func() {
			u := stickerbot.User{ID: stickerbot.UserID("user-" + strconv.Itoa(i)), TgID: int64(1000 + i)}
			_, err := svc.AddSticker(t.Context(), u, "photo", smile)
			errs <- err
		})
	}
	for range stickerbot.MaxImageJobs {
		<-files.arrived
	}
	select {
	case <-files.arrived:
		t.Error("a download started beyond the limit")
	case <-time.After(50 * time.Millisecond):
	}
	close(files.open)
	wg.Wait()
	close(errs)

	for err := range errs {
		require.NoError(t, err)
	}
	require.Equal(t, stickerbot.MaxImageJobs, files.peak)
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
