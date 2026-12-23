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

func TestPreviewMosaic(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	sized := stickerbottest.FakeConverter{W: 800, H: 600}
	landscape := stickerbot.MosaicPreview{
		Grids: stickerbot.Grids(800, 600), Width: 800, Height: 600, FreeLeft: stickerbot.FreeMosaics,
	}
	with := func(p stickerbot.MosaicPreview, change func(*stickerbot.MosaicPreview)) stickerbot.MosaicPreview {
		change(&p)
		return p
	}
	tests := []struct {
		name  string
		conv  stickerbottest.FakeConverter
		setup func(t *testing.T, e *env)
		in    stickerbot.MosaicChoice
		want  stickerbot.MosaicPreview
		err   error
	}{
		{
			name: "the first: about 18 tiles", conv: sized,
			want: with(landscape, func(p *stickerbot.MosaicPreview) {
				p.PNG, p.Grid, p.CropLoss = []byte("mosaic:5x4:photo"), stickerbot.Grid{Cols: 5, Rows: 4}, 6
			}),
		},
		{
			name: "another grid", conv: sized, in: stickerbot.MosaicChoice{Grid: stickerbot.Grid{Cols: 8, Rows: 6}},
			want: with(landscape, func(p *stickerbot.MosaicPreview) {
				p.PNG, p.Grid = []byte("mosaic:8x6:photo"), stickerbot.Grid{Cols: 8, Rows: 6}
			}),
		},
		{
			name: "a known size is not read again", conv: stickerbottest.FakeConverter{},
			in: stickerbot.MosaicChoice{Width: 3000, Height: 100},
			want: stickerbot.MosaicPreview{
				PNG: []byte("mosaic:10x1:photo"), Grid: stickerbot.Grid{Cols: 10, Rows: 1}, Grids: []stickerbot.Grid{{Cols: 10, Rows: 1}},
				Width: 3000, Height: 100, CropLoss: 67, FreeLeft: stickerbot.FreeMosaics,
			},
		},
		{
			name: "no free mosaics left", conv: sized, in: stickerbot.MosaicChoice{Grid: stickerbot.Grid{Cols: 3, Rows: 2}},
			setup: func(t *testing.T, e *env) { e.makeMosaics(t, stickerbot.FreeMosaics) },
			want: with(landscape, func(p *stickerbot.MosaicPreview) {
				p.PNG, p.Grid, p.CropLoss, p.FreeLeft = []byte("mosaic:3x2:photo"), stickerbot.Grid{Cols: 3, Rows: 2}, 11, 0
			}),
		},
		{
			name: "pro", conv: sized, in: stickerbot.MosaicChoice{Grid: stickerbot.Grid{Cols: 8, Rows: 6}}, setup: paidBy(alice, "ch"),
			want: with(landscape, func(p *stickerbot.MosaicPreview) {
				p.PNG, p.Grid, p.FreeLeft = []byte("mosaic:8x6:photo"), stickerbot.Grid{Cols: 8, Rows: 6}, -1
			}),
		},
		{name: "a grid out of bounds", conv: sized, in: stickerbot.MosaicChoice{Grid: stickerbot.Grid{Cols: 11, Rows: 1}}, err: stickerbot.ErrBadGrid},
		{name: "no grid for the picture", err: stickerbot.ErrBadGrid},
		{name: "unreadable", conv: stickerbottest.FakeConverter{Err: boom}, err: boom},
		{name: "not downloaded", conv: sized, setup: func(_ *testing.T, e *env) { e.files.Fail("Download", boom) }, err: boom},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(tt.conv)
			if tt.setup != nil {
				tt.setup(t, e)
			}
			downloads, calls := e.files.Count("Download"), e.sets.Calls()
			tt.in.FileID = "photo"
			for i := range 2 { // the slot is given back
				got, err := e.svc.PreviewMosaic(t.Context(), alice, tt.in)

				require.ErrorIs(t, err, tt.err)
				require.Equal(t, tt.want, got)
				require.Equal(t, downloads+i+1, e.files.Count("Download"), "one download a preview")
			}
			require.Equal(t, calls, e.sets.Calls(), "nothing is published")
		})
	}
}

// makeMosaics uses up n of alice's mosaics.
func (e *env) makeMosaics(t *testing.T, n int) {
	t.Helper()
	for range n {
		_, err := e.svc.MakeMosaic(t.Context(), alice, "p", stickerbot.Grid{Cols: 2, Rows: 1})
		require.NoError(t, err)
	}
}

// Looking at previews does not use up the free mosaics.
func TestPreviewMosaicIsFree(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	for _, g := range stickerbot.Grids(800, 600) {
		_, err := e.svc.PreviewMosaic(t.Context(), alice, stickerbot.MosaicChoice{FileID: "p", Grid: g})
		require.NoError(t, err)
	}
	e.makeMosaics(t, stickerbot.FreeMosaics)
}

func TestMakeMosaic(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	ctx := context.Background()

	g := stickerbot.Grid{Cols: 5, Rows: 4}
	m, err := e.svc.MakeMosaic(ctx, alice, "photo", g)
	require.NoError(t, err)
	require.Equal(t, stickerbot.KindMosaic, m.Pack.Kind)
	require.Equal(t, g, m.Pack.Grid)
	require.Equal(t, 1, e.files.Count("Download"))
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
}

func TestMosaicBadInput(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	_, err := e.svc.MakeMosaic(context.Background(), alice, "p", stickerbot.Grid{Cols: 11, Rows: 1})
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
