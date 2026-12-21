package convert

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"testing"

	"github.com/stretchr/testify/require"
	xdraw "golang.org/x/image/draw"
)

const (
	stickerSide  = 512
	stickerLimit = 512 * 1024
)

func encodeTest(t *testing.T, img image.Image, asJPEG bool) []byte {
	t.Helper()
	var buf bytes.Buffer
	if asJPEG {
		require.NoError(t, jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}))
	} else {
		require.NoError(t, png.Encode(&buf, img))
	}
	return buf.Bytes()
}

// noise is the worst case for PNG compression.
func noise(w, h int, alpha bool) *image.NRGBA {
	r := rand.New(rand.NewPCG(1, 2))
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = uint8(r.IntN(256))
		if !alpha && i%4 == 3 {
			img.Pix[i] = 255
		}
	}
	return img
}

func TestStickerPNGSize(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		img          image.Image
		jpeg         bool
		wantW, wantH int
	}{
		{"landscape noise", noise(1600, 900, false), true, 512, 288},
		{"portrait transparent noise", noise(300, 1000, true), false, 153, 512},
		{"small square is scaled up", noise(64, 64, false), false, 512, 512},
		{"thin line", noise(2000, 3, false), false, 512, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			out, err := StickerPNG(context.Background(), encodeTest(t, tt.img, tt.jpeg), stickerSide, stickerLimit)
			require.NoError(t, err)
			require.LessOrEqual(t, len(out), stickerLimit)
			cfg, format, err := image.DecodeConfig(bytes.NewReader(out))
			require.NoError(t, err)
			require.Equal(t, "png", format)
			require.Equal(t, tt.wantW, cfg.Width)
			require.Equal(t, tt.wantH, cfg.Height)
		})
	}
}

func TestStickerPNGKeepsTransparency(t *testing.T) {
	t.Parallel()
	img := image.NewNRGBA(image.Rect(0, 0, 100, 100))
	img.Set(50, 50, color.NRGBA{R: 255, A: 255})
	out, err := StickerPNG(context.Background(), encodeTest(t, img, false), stickerSide, stickerLimit)
	require.NoError(t, err)
	dec, err := png.Decode(bytes.NewReader(out))
	require.NoError(t, err)
	_, _, _, a := dec.At(0, 0).RGBA()
	require.Zero(t, a)
}

func TestStickerPNGRejects(t *testing.T) {
	t.Parallel()
	_, err := StickerPNG(context.Background(), []byte("not an image"), stickerSide, stickerLimit)
	require.ErrorIs(t, err, ErrUnsupportedFormat)
	_, err = StickerPNG(context.Background(), []byte("x"), 0, stickerLimit)
	require.ErrorIs(t, err, ErrInvalidTarget)
}

func TestStickerScaler(t *testing.T) {
	for _, tt := range []struct {
		name           string
		sw, sh, dw, dh int
		want           xdraw.Scaler
	}{
		{"25 Mpx sticker", 5000, 5000, 512, 512, xdraw.CatmullRom},
		{"50 tiles", 5000, 2500, 1000, 500, xdraw.CatmullRom},
		{"wide", maxPixels, 1, 512, 1, xdraw.ApproxBiLinear},
		{"tall", 1, maxPixels, 1, 512, xdraw.ApproxBiLinear},
		{"large intermediate", 5, maxPixels / 5, 1000, 500, xdraw.ApproxBiLinear},
	} {
		t.Run(tt.name, func(t *testing.T) {
			require.True(t, stickerScaler(tt.sw, tt.sh, tt.dw, tt.dh) == tt.want)
		})
	}
}

// longImage supplies extreme dimensions without allocating a huge frame.
type longImage struct{ bounds image.Rectangle }

func (i longImage) Bounds() image.Rectangle { return i.bounds }
func (i longImage) ColorModel() color.Model { return color.NRGBAModel }
func (i longImage) RGBA64At(x, y int) color.RGBA64 {
	return color.RGBA64Model.Convert(i.At(x, y)).(color.RGBA64)
}
func (i longImage) At(x, y int) color.Color {
	if max(x, y) < maxPixels/2 {
		return color.NRGBA{R: 255, A: 128}
	}
	return color.NRGBA{}
}

func TestResizeExtremeAspectKeepsAlpha(t *testing.T) {
	for _, tt := range []struct {
		src, dst image.Rectangle
	}{
		{image.Rect(0, 0, maxPixels, 1), image.Rect(0, 0, 512, 1)},
		{image.Rect(0, 0, 1, maxPixels), image.Rect(0, 0, 1, 512)},
	} {
		img := resize(longImage{tt.src}, tt.src, tt.dst.Dx(), tt.dst.Dy())
		require.Equal(t, tt.dst, img.Bounds())
		require.Equal(t, color.NRGBA{R: 255, A: 128}, img.NRGBAAt(0, 0))
		require.Equal(t, color.NRGBA{}, img.NRGBAAt(tt.dst.Max.X-1, tt.dst.Max.Y-1))
	}
}

func TestStickerRenderCanceled(t *testing.T) {
	data := encodeTest(t, image.NewRGBA(image.Rect(0, 0, 10, 10)), false)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := StickerPNG(ctx, data, stickerSide, stickerLimit)
	require.ErrorIs(t, err, ErrTimeout)
	_, err = TilesPNG(ctx, data, 2, 1, 100, stickerLimit)
	require.ErrorIs(t, err, ErrTimeout)
}

func TestTilesPNG(t *testing.T) {
	t.Parallel()
	colors := []color.NRGBA{
		{R: 255, A: 255}, {G: 255, A: 255}, {B: 255, A: 255},
		{R: 255, G: 255, A: 128}, {}, {R: 255, B: 255, A: 255},
	}
	// A 400x200 source has 50 pixels of excess width on either side.
	img := image.NewNRGBA(image.Rect(0, 0, 400, 200))
	for i, c := range colors {
		x, y := 50+(i%3)*100, (i/3)*100
		draw.Draw(img, image.Rect(x, y, x+100, y+100), image.NewUniform(c), image.Point{}, draw.Src)
	}
	data := encodeTest(t, img, false)
	tiles, err := TilesPNG(t.Context(), data, 3, 2, 100, stickerLimit)
	require.NoError(t, err)
	require.Len(t, tiles, len(colors))
	for i, tile := range tiles {
		dec, err := png.Decode(bytes.NewReader(tile))
		require.NoError(t, err)
		require.Equal(t, image.Rect(0, 0, 100, 100), dec.Bounds())
		for _, p := range []image.Point{{X: 10, Y: 10}, {X: 50, Y: 50}, {X: 90, Y: 90}} {
			require.Equal(t, colors[i], color.NRGBAModel.Convert(dec.At(p.X, p.Y)), "tile %d, pixel %v", i, p)
		}
	}
}

func TestTilesPNGExifOrientation(t *testing.T) {
	t.Parallel()
	img := image.NewRGBA(image.Rect(0, 0, 300, 200))
	colors := []color.RGBA{
		{R: 255, A: 255}, {G: 255, A: 255}, {B: 255, A: 255},
		{R: 255, G: 255, A: 255}, {R: 255, B: 255, A: 255}, {G: 255, B: 255, A: 255},
	}
	for i, c := range colors {
		x, y := (i%3)*100, (i/3)*100
		draw.Draw(img, image.Rect(x, y, x+100, y+100), image.NewUniform(c), image.Point{}, draw.Src)
	}
	tiles, err := TilesPNG(t.Context(), jpegWithOrientation(t, img, 6), 2, 3, 100, stickerLimit)
	require.NoError(t, err)
	require.Len(t, tiles, 6)
	for i, source := range []int{3, 0, 4, 1, 5, 2} {
		dec, err := png.Decode(bytes.NewReader(tiles[i]))
		require.NoError(t, err)
		got := color.RGBAModel.Convert(dec.At(50, 50)).(color.RGBA)
		want := colors[source]
		require.InDelta(t, want.R, got.R, 4, "tile %d red", i)
		require.InDelta(t, want.G, got.G, 4, "tile %d green", i)
		require.InDelta(t, want.B, got.B, 4, "tile %d blue", i)
		require.Equal(t, want.A, got.A)
	}
}

func TestCenterCrop(t *testing.T) {
	t.Parallel()
	tests := []struct {
		b          image.Rectangle
		cols, rows int
		want       image.Rectangle
	}{
		{image.Rect(0, 0, 900, 400), 2, 1, image.Rect(50, 0, 850, 400)},
		{image.Rect(0, 0, 400, 900), 1, 1, image.Rect(0, 250, 400, 650)},
		{image.Rect(0, 0, 300, 200), 3, 2, image.Rect(0, 0, 300, 200)},
	}
	for _, tt := range tests {
		require.Equal(t, tt.want, centerCrop(tt.b, tt.cols, tt.rows))
	}
}

func TestMedianCutPalette(t *testing.T) {
	t.Parallel()
	pal := medianCut(noise(200, 200, true), 256)
	require.Len(t, pal, 256)
	flat := image.NewNRGBA(image.Rect(0, 0, 10, 10))
	require.Len(t, medianCut(flat, 256), 1, "one color needs one entry")
}
