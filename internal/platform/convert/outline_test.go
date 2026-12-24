package convert

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"math/rand/v2"
	"testing"

	"github.com/stretchr/testify/require"
)

var (
	red   = color.NRGBA{R: 255, A: 255}
	white = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	empty = color.NRGBA{}
)

// patches is a clear picture of w×h with rectangles of plain color on it.
func patches(w, h int, colors map[image.Rectangle]color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for r, c := range colors {
		draw.Draw(img, r, image.NewUniform(c), image.Point{}, draw.Src)
	}
	return img
}

func filled(w, h int, c color.NRGBA) *image.NRGBA {
	return patches(w, h, map[image.Rectangle]color.NRGBA{image.Rect(0, 0, w, h): c})
}

// renderSticker is the finished sticker, decoded.
func renderSticker(t *testing.T, img image.Image, spec StickerSpec) *image.NRGBA {
	t.Helper()
	out, err := StickerPNG(t.Context(), encodeTest(t, img, false), spec)
	require.NoError(t, err)
	require.LessOrEqual(t, len(out), spec.MaxBytes)
	dec, err := png.Decode(bytes.NewReader(out))
	require.NoError(t, err)
	require.Equal(t, spec.Side, max(dec.Bounds().Dx(), dec.Bounds().Dy()))
	pic := image.NewNRGBA(dec.Bounds())
	for y := range pic.Rect.Dy() {
		for x := range pic.Rect.Dx() {
			pic.Set(x, y, dec.At(x, y))
		}
	}
	return pic
}

// The sources are as large as the picture inside the outline, so it is only
// moved, not scaled, and every pixel's distance to it is known.
func TestStickerPNG_outline(t *testing.T) {
	t.Parallel()
	const width, inside = 16, stickerSide - 2*16
	tests := []struct {
		name string
		w, h int
		pic  image.Rectangle // solid; the rest is clear
	}{
		{"in the middle", inside, inside, image.Rect(100, 150, 300, 250)},
		{"touches three edges", inside, inside, image.Rect(0, 0, 200, inside)},
		{"touches every edge but for one row", inside, inside, image.Rect(0, 1, inside, inside)},
		{"wide", inside, 90, image.Rect(0, 0, 300, 90)},
		{"tall", 90, inside, image.Rect(0, 200, 90, inside)},
		{"thin line", inside, 1, image.Rect(0, 0, 100, 1)},
		{"one pixel", inside, inside, image.Rect(240, 240, 241, 241)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			src := patches(tt.w, tt.h, map[image.Rectangle]color.NRGBA{tt.pic: red})
			spec := plainSticker
			spec.Outline = width

			got := renderSticker(t, src, spec)

			require.Equal(t, image.Rect(0, 0, tt.w+2*width, tt.h+2*width), got.Bounds())
			pic := tt.pic.Add(image.Pt(width, width))
			for y := range got.Rect.Dy() {
				for x := range got.Rect.Dx() {
					dx := max(pic.Min.X-x, x-(pic.Max.X-1), 0)
					dy := max(pic.Min.Y-y, y-(pic.Max.Y-1), 0)
					far, c := math.Hypot(float64(dx), float64(dy)), got.NRGBAAt(x, y)
					want := empty
					switch {
					case far == 0:
						want = red
					case far <= width:
						want = white
					case far < width+1: // the smooth edge: white, more or less clear
						want = color.NRGBA{R: 255, G: 255, B: 255, A: c.A}
					}
					if c != want {
						t.Fatalf("%d,%d is %.1f pixels from the picture: want %v, got %v", x, y, far, want, c)
					}
				}
			}
		})
	}
}

// Glass and glow stay see-through where there is no outline behind them, and
// show it where there is.
func TestStickerPNG_outlineBehindSeeThrough(t *testing.T) {
	t.Parallel()
	const width, inside = 16, stickerSide - 2*16
	solid := image.Rect(0, 0, 200, inside)
	glow, glass := color.NRGBA{G: 200, A: 100}, color.NRGBA{B: 200, A: 200}
	src := patches(inside, inside, map[image.Rectangle]color.NRGBA{
		solid:                                red,
		image.Rect(200, 0, 300, 50):          glow,
		image.Rect(400, 400, inside, inside): glass,
	})
	spec := plainSticker
	spec.Outline = width
	got := renderSticker(t, src, spec)
	onWhite := func(c color.NRGBA) color.NRGBA {
		mix := func(v uint8) uint8 { return uint8(math.Round((float64(v)*float64(c.A) + 255*float64(255-c.A)) / 255)) }
		return color.NRGBA{R: mix(c.R), G: mix(c.G), B: mix(c.B), A: 255}
	}
	for _, tt := range []struct {
		name string
		area image.Rectangle // of the source
		want color.NRGBA
	}{
		{"solid", solid, red},
		{"glow by the edge", image.Rect(200, 0, 200+width, 50), onWhite(glow)},
		{"glow far from it", image.Rect(200+width+1, 0, 300, 50), glow},
		{"glass", image.Rect(400, 400, inside, inside), onWhite(glass)},
		{"nothing", image.Rect(320, 100, 370, 300), empty},
	} {
		area := tt.area.Add(image.Pt(width, width))
		for y := area.Min.Y; y < area.Max.Y; y++ {
			for x := area.Min.X; x < area.Max.X; x++ {
				if c := got.NRGBAAt(x, y); c != tt.want {
					t.Fatalf("%s at %d,%d: want %v, got %v", tt.name, x, y, tt.want, c)
				}
			}
		}
	}
}

func TestDilate(t *testing.T) {
	t.Parallel()
	const w, h = 60, 40
	rng := rand.New(rand.NewPCG(1, 2))
	mask := image.NewAlpha(image.Rect(0, 0, w, h))
	for i := range mask.Pix {
		mask.Pix[i] = uint8(rng.IntN(solidAlpha)) // too faint to count
	}
	solid := make([]image.Point, 12)
	for i := range solid {
		solid[i] = image.Pt(rng.IntN(w), rng.IntN(h))
		mask.SetAlpha(solid[i].X, solid[i].Y, color.Alpha{A: solidAlpha})
	}
	for _, r := range []int{0, 1, 2, 5, 9, 100} {
		got := dilate(mask, r)
		for y := range h {
			for x := range w {
				nearest := math.Inf(1)
				for _, p := range solid {
					nearest = min(nearest, math.Hypot(float64(p.X-x), float64(p.Y-y)))
				}
				want := 255 * max(0, min(1, float64(r)+1-nearest))
				require.InDelta(t, want, got.AlphaAt(x, y).A, 0.51, "radius %d at %d,%d", r, x, y)
			}
		}
	}
}
