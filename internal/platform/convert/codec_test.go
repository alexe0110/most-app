package convert

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/image/draw"
)

// gradient changes slowly, so that a joint of two strips would be seen; alpha changes too
// unless it is opaque.
func gradient(r image.Rectangle, opaque bool) *image.NRGBA {
	img := image.NewNRGBA(r)
	for y := range r.Dy() {
		for x := range r.Dx() {
			c := color.NRGBA{R: uint8(255 * y / r.Dy()), G: uint8(255 * x / r.Dx()), B: uint8(127 * (x + y) / (r.Dx() + r.Dy())), A: 255}
			if !opaque {
				c.A = uint8(100 + 100*y/r.Dy())
			}
			img.SetNRGBA(r.Min.X+x, r.Min.Y+y, c)
		}
	}
	return img
}

// Strips give the picture that scaling in one piece does, with no seams.
func TestScaleStrips(t *testing.T) {
	tests := []struct {
		name string
		img  image.Image
		w, h int
		diff int // of a channel, at most
	}{
		{"noise", noiseImage(90, 400), 72, 320, 1},
		{"one strip", noiseImage(90, 100), 72, 80, 0},
		{"rows do not divide evenly", gradient(image.Rect(0, 0, 90, 404), true), 72, 323, 1},
		{"transparent, not at the origin", gradient(image.Rect(7, 9, 98, 410), false), 72, 320, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, whole := image.NewRGBA(image.Rect(0, 0, tt.w, tt.h)), image.NewRGBA(image.Rect(0, 0, tt.w, tt.h))
			draw.CatmullRom.Scale(whole, whole.Rect, tt.img, tt.img.Bounds(), draw.Over, nil)

			scaleStrips(got, tt.img, stripRows, draw.CatmullRom)

			worst := 0
			for i, v := range whole.Pix {
				worst = max(worst, int(v)-int(got.Pix[i]), int(got.Pix[i])-int(v))
			}
			require.LessOrEqual(t, worst, tt.diff)
		})
	}
}

func TestScaleDown_size(t *testing.T) {
	for name, tt := range map[string]struct{ w, h, wantW, wantH int }{
		"even":                      {500, 400, 400, 320},
		"rounded down":              {203, 101, 162, 80},
		"a pixel":                   {1, 1, 1, 1},
		"too wide even for a strip": {200_000, 40, 160_000, 32},
	} {
		t.Run(name, func(t *testing.T) {
			got := scaleDown(image.NewGray(image.Rect(0, 0, tt.w, tt.h)))
			require.Equal(t, image.Rect(0, 0, tt.wantW, tt.wantH), got.Bounds())
		})
	}
}

// In one piece the kernel alone would take 140 MB here.
func TestScaleDown_memory(t *testing.T) {
	img := image.NewGray(image.Rect(0, 0, 2400, 2300))
	runtime.GC()
	stop := sampleRenderMemory()

	small := scaleDown(img)

	require.Less(t, stop().heap, uint64(100<<20))
	require.Equal(t, image.Rect(0, 0, 1920, 1840), small.Bounds())
}

// The quick look at a PNG saves time and never changes the picture: it is the largest copy
// that fits, at whichever level it was encoded.
func TestCompressPNG_largestThatFits(t *testing.T) {
	checks := image.NewNRGBA(image.Rect(0, 0, 180, 140))
	for y := range 140 {
		for x := range 180 {
			checks.SetNRGBA(x, y, color.NRGBA{R: uint8((x/13 + y/7) % 5 * 50), G: uint8(x / 29 % 3 * 80), B: uint8(y / 31 % 4 * 60), A: 255})
		}
	}
	white := image.NewGray(image.Rect(0, 0, 200, 130))
	draw.Draw(white, white.Rect, image.White, image.Point{}, draw.Src)
	pictures := map[string]image.Image{"noise": noiseImage(100, 80), "gradient": gradient(image.Rect(0, 0, 140, 100), true), "a few colors": checks, "one color": white}
	for name, img := range pictures {
		t.Run(name, func(t *testing.T) {
			var sizes [][]byte // of the picture and its copies, at the best level
			for cur := img; len(sizes) < 4; cur = scaleDown(cur) {
				out, err := encodePNG(cur)
				require.NoError(t, err)
				sizes = append(sizes, out)
			}
			for i, limit := range sizes {
				want := sizes[i]
				for _, larger := range sizes[:i] {
					if len(larger) <= len(limit) {
						want = larger
						break
					}
				}

				got, err := compressPNG(t.Context(), img, len(limit))

				require.NoError(t, err)
				require.LessOrEqual(t, len(got), len(limit))
				require.True(t, bytes.Equal(pixels(t, want), pixels(t, got)), "limit %d", len(limit))
			}
		})
	}
}

// pixels are the size and the colors of a PNG.
func pixels(t *testing.T, data []byte) []byte {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(data))
	require.NoError(t, err)
	b := img.Bounds()
	rgba := image.NewNRGBA(b)
	draw.Draw(rgba, b, img, b.Min, draw.Src)
	return fmt.Appendf(rgba.Pix, "%v", b)
}

// A noisy picture that fits right away is not encoded at the slow level.
func TestCompressPNG_noisyFitsQuickly(t *testing.T) {
	img := noiseImage(160, 120)
	quick, err := encodePNGLevel(img, png.DefaultCompression)
	require.NoError(t, err)

	got, err := compressPNG(t.Context(), img, len(quick))

	require.NoError(t, err)
	require.True(t, bytes.Equal(quick, got))
}

// endingContext ends after its error has been asked for a number of times.
type endingContext struct {
	context.Context
	left int
}

func (c *endingContext) Err() error {
	if c.left--; c.left < 0 {
		return context.Canceled
	}
	return nil
}

// A canceled compression stops at the next step, whichever it is at.
func TestCompress_stopsBetweenSteps(t *testing.T) {
	img := noiseImage(160, 120)
	for name, compress := range map[string]func(context.Context, image.Image, int) ([]byte, error){"jpeg": compressJPEG, "png": compressPNG} {
		t.Run(name, func(t *testing.T) {
			steps := &endingContext{Context: t.Context(), left: 1000}
			_, err := compress(steps, img, 500)
			require.NoError(t, err)
			asked := 1000 - steps.left
			require.Greater(t, asked, 3)

			for n := range asked {
				_, err := compress(&endingContext{Context: t.Context(), left: n}, img, 500)
				require.ErrorIs(t, err, context.Canceled)
			}
		})
	}
}
