package stickerbot_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

func TestGrids(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		w, h int
		want []stickerbot.Grid
	}{
		{"square", 1000, 1000, []stickerbot.Grid{{3, 3}, {4, 4}, {6, 6}, {7, 7}}},
		{"landscape 4:3", 800, 600, []stickerbot.Grid{{3, 2}, {5, 4}, {7, 5}, {8, 6}}},
		{"portrait", 600, 800, []stickerbot.Grid{{2, 3}, {4, 5}, {5, 7}, {6, 8}}},
		{"panorama", 4000, 500, []stickerbot.Grid{{8, 1}, {10, 1}}},
		{"a line", 25_000_000, 1, []stickerbot.Grid{{10, 1}}},
		{"a standing line", 1, 25_000_000, []stickerbot.Grid{{1, 10}}},
		{"one pixel", 1, 1, []stickerbot.Grid{{3, 3}, {4, 4}, {6, 6}, {7, 7}}},
		{"empty", 0, 100, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := stickerbot.Grids(tt.w, tt.h)
			require.Equal(t, tt.want, got)
			for _, g := range got {
				require.True(t, g.Valid(), g.String())
			}
		})
	}
}

// Whatever the proportions, there is a grid to offer: a picture with a size never
// ends in ErrBadGrid.
func TestGrids_neverEmpty(t *testing.T) {
	t.Parallel()
	const pixels = 25_000_000 // the largest picture the converter takes
	check := func(w, h int) {
		grids := stickerbot.Grids(w, h)
		require.NotEmpty(t, grids, "%d×%d", w, h)
		for _, g := range grids {
			require.True(t, g.Valid(), "%d×%d: %s", w, h, g)
		}
	}
	for w := 1; w <= 300; w++ {
		for h := 1; h <= 300; h++ {
			check(w, h)
		}
	}
	for long := 1; long <= pixels; long += long/50 + 1 {
		check(long, 1)
		check(1, long)
		check(long, pixels/long)
	}
}

func TestCropLoss(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		w, h int
		g    stickerbot.Grid
		want int // percent
	}{
		{"exact fit", 800, 600, stickerbot.Grid{Cols: 8, Rows: 6}, 0},
		{"exact fit of a small grid", 3000, 1000, stickerbot.Grid{Cols: 3, Rows: 1}, 0},
		{"panorama", 3000, 100, stickerbot.Grid{Cols: 10, Rows: 1}, 67},
		{"tall panorama", 100, 3000, stickerbot.Grid{Cols: 1, Rows: 10}, 67},
		{"sides", 800, 600, stickerbot.Grid{Cols: 5, Rows: 4}, 6},
		{"top and bottom", 600, 800, stickerbot.Grid{Cols: 4, Rows: 5}, 6},
		{"less than half a percent", 1000, 999, stickerbot.Grid{Cols: 4, Rows: 4}, 0},
		{"a line: something stays", 25_000_000, 1, stickerbot.Grid{Cols: 10, Rows: 1}, 99},
		{"unknown size", 0, 0, stickerbot.Grid{Cols: 3, Rows: 2}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tt.want, stickerbot.CropLoss(tt.w, tt.h, tt.g))
		})
	}
}

func TestGridValid(t *testing.T) {
	t.Parallel()
	tests := []struct {
		g    stickerbot.Grid
		want bool
	}{
		{stickerbot.Grid{Cols: 1, Rows: 2}, true},
		{stickerbot.Grid{Cols: 1, Rows: 1}, false},
		{stickerbot.Grid{Cols: 10, Rows: 5}, true},
		{stickerbot.Grid{Cols: 10, Rows: 6}, false},
		{stickerbot.Grid{Cols: 11, Rows: 1}, false},
		{stickerbot.Grid{Cols: 0, Rows: 5}, false},
	}
	for _, tt := range tests {
		require.Equal(t, tt.want, tt.g.Valid(), tt.g.String())
	}
}
