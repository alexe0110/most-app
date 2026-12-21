package stickerbot_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

func TestMakeMosaic(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	ctx := context.Background()

	offer, err := e.svc.OfferMosaic(ctx, alice, "photo")
	require.NoError(t, err)
	require.Equal(t, stickerbot.FreeMosaics, offer.FreeLeft)
	require.Equal(t, stickerbot.Grids(800, 600), offer.Grids)

	g := offer.Grids[1]
	m, err := e.svc.MakeMosaic(ctx, alice, "photo", g)
	require.NoError(t, err)
	require.Equal(t, stickerbot.KindMosaic, m.Pack.Kind)
	require.Equal(t, g, m.Pack.Grid)
	require.Equal(t, g.Tiles(), m.Pack.Count)
	require.Len(t, m.EmojiIDs, g.Tiles())
	require.Equal(t, "Мозаика @"+bot, m.Pack.Title)
	require.Contains(t, m.Pack.Link(), "https://t.me/addemoji/")
	set := e.sets.Set(m.Pack.Name)
	require.Equal(t, stickerbot.KindMosaic, set.Kind)
	require.Equal(t, []string{stickerbot.MosaicEmoji}, set.Emoji[0])

	// A mosaic never becomes the current sticker pack.
	_, err = e.repo.CurrentPack(ctx, alice.ID)
	require.ErrorIs(t, err, stickerbot.ErrNotFound)
}

func TestMosaicFreeQuota(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	ctx := context.Background()
	g := stickerbot.Grid{Cols: 3, Rows: 2}
	for range stickerbot.FreeMosaics {
		m, err := e.svc.MakeMosaic(ctx, alice, "p", g)
		require.NoError(t, err)
		// Deleting a mosaic does not give the free one back.
		_, err = e.svc.DeletePack(ctx, alice, m.Pack.ID)
		require.NoError(t, err)
	}
	_, err := e.svc.MakeMosaic(ctx, alice, "p", g)
	require.ErrorIs(t, err, stickerbot.ErrMosaicLimit)
	_, err = e.svc.OfferMosaic(ctx, alice, "p")
	require.ErrorIs(t, err, stickerbot.ErrMosaicLimit)

	st, err := e.svc.Status(ctx, alice)
	require.NoError(t, err)
	require.Zero(t, st.FreeLeft)

	// The window slides: a month later they are free again.
	e.advance(stickerbot.FreeWindow + time.Minute)
	_, err = e.svc.MakeMosaic(ctx, alice, "p", g)
	require.NoError(t, err)
}

func TestMosaicPro(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	ctx := context.Background()
	_, err := e.svc.CompletePayment(ctx, proPayment(alice, "ch"))
	require.NoError(t, err)
	g := stickerbot.Grid{Cols: 2, Rows: 2}
	for range stickerbot.FreeMosaics + 2 {
		m, err := e.svc.MakeMosaic(ctx, alice, "p", g)
		require.NoError(t, err)
		require.Equal(t, "Мозаика", m.Pack.Title)
	}
	offer, err := e.svc.OfferMosaic(ctx, alice, "p")
	require.NoError(t, err)
	require.Equal(t, -1, offer.FreeLeft)
}

func TestMosaicBadInput(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	_, err := e.svc.MakeMosaic(context.Background(), alice, "p", stickerbot.Grid{Cols: 11, Rows: 1})
	require.ErrorIs(t, err, stickerbot.ErrBadGrid)

	flat := newEnv(stickerbottest.FakeConverter{W: 0, H: 0})
	_, err = flat.svc.OfferMosaic(context.Background(), alice, "p")
	require.ErrorIs(t, err, stickerbot.ErrBadGrid)
}

func TestMosaicWithoutEmojiIDs(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	e.sets.Fail("Get", context.DeadlineExceeded)
	m, err := e.svc.MakeMosaic(context.Background(), alice, "p", stickerbot.Grid{Cols: 2, Rows: 1})
	require.NoError(t, err, "the set exists; only the message can't be assembled")
	require.Nil(t, m.EmojiIDs)
}

func TestMakeMosaicSettlesTheSet(t *testing.T) {
	t.Parallel()
	g := stickerbot.Grid{Cols: 2, Rows: 1}
	tests := []struct {
		name  string
		setup func(e *env)
		want  error
		sets  []int // tiles in each set in Telegram
	}{
		{
			name:  "telegram created but the answer was lost",
			setup: func(e *env) { e.sets.Lose("Create", context.DeadlineExceeded) },
			sets:  []int{2},
		},
		{
			name:  "mosaic not stored after telegram created",
			setup: func(e *env) { e.repo.Fail("CreatePack", context.DeadlineExceeded) },
			want:  context.DeadlineExceeded,
		},
		{
			name: "telegram created, the answer was lost and the set cannot be read",
			setup: func(e *env) {
				e.sets.Lose("Create", context.DeadlineExceeded)
				e.sets.Fail("Get", errors.New("telegram is down"))
			},
			want: stickerbot.ErrSetUnconfirmed,
			sets: []int{2},
		},
		{
			name: "mosaic not stored and the cleanup fails",
			setup: func(e *env) {
				e.repo.Fail("CreatePack", errors.New("db down"))
				e.sets.Fail("DeleteSet", errors.New("cleanup failed"))
			},
			want: stickerbot.ErrOrphanSet,
			sets: []int{2},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := defaultEnv()
			tt.setup(e)

			m, err := e.svc.MakeMosaic(context.Background(), alice, "p", g)

			require.ErrorIs(t, err, tt.want)
			require.Equal(t, tt.sets, e.sets.Sizes())
			require.Equal(t, 1, e.sets.Count("Create"))
			if tt.want == nil {
				require.Len(t, m.EmojiIDs, g.Tiles())
				require.Len(t, e.repo.Live(alice.ID), 1)
				return
			}
			// Nothing is stored, so the free mosaic is not used up.
			st, err := e.svc.Status(context.Background(), alice)
			require.NoError(t, err)
			require.Equal(t, stickerbot.FreeMosaics, st.FreeLeft)
		})
	}
}
