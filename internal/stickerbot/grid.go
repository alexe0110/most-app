package stickerbot

import (
	"fmt"
	"math"
)

// Mosaic bounds. One createNewStickerSet call takes at most 50 stickers, so a
// mosaic is made in one call; ten a side keeps a row on one line of a phone.
const (
	MaxMosaicTiles = 50
	MaxMosaicSide  = 10
	// TileSize is the side of a custom emoji, in pixels.
	TileSize = 100
)

// Grid is the size of a mosaic in tiles.
type Grid struct {
	Cols, Rows int
}

// Tiles is the number of emoji in the grid.
func (g Grid) Tiles() int { return g.Cols * g.Rows }

// Valid reports whether the grid fits the mosaic bounds.
func (g Grid) Valid() bool {
	return g.Cols >= 1 && g.Rows >= 1 && g.Cols <= MaxMosaicSide && g.Rows <= MaxMosaicSide &&
		g.Tiles() >= 2 && g.Tiles() <= MaxMosaicTiles
}

func (g Grid) String() string { return fmt.Sprintf("%d×%d", g.Cols, g.Rows) }

// gridTargets are the approximate tile counts offered, from small to the maximum.
var gridTargets = [...]float64{8, 18, 32, MaxMosaicTiles}

// Grids offers mosaic sizes for an image of w×h pixels: grids close to the
// image's proportions with about 8, 18, 32 and 50 tiles, smallest first,
// without repeats. A very long image gets fewer options, since a side is capped.
func Grids(w, h int) []Grid {
	if w <= 0 || h <= 0 {
		return nil
	}
	ratio := float64(w) / float64(h)
	var out []Grid
	for _, target := range gridTargets {
		g := Grid{Cols: clampSide(math.Round(math.Sqrt(target * ratio)))}
		g.Rows = clampSide(math.Round(float64(g.Cols) / ratio))
		for g.Tiles() > MaxMosaicTiles {
			if g.Cols >= g.Rows {
				g.Cols--
			} else {
				g.Rows--
			}
		}
		if !g.Valid() || (len(out) > 0 && out[len(out)-1] == g) {
			continue
		}
		out = append(out, g)
	}
	return out
}

func clampSide(v float64) int {
	return int(math.Max(1, math.Min(MaxMosaicSide, v)))
}
