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
