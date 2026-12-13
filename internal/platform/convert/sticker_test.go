package convert

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"testing"

	"github.com/stretchr/testify/require"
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

func TestTilesPNG(t *testing.T) {
	t.Parallel()
	data := encodeTest(t, noise(900, 400, true), false)
	tiles, err := TilesPNG(context.Background(), data, 5, 2, 100, stickerLimit)
	require.NoError(t, err)
	require.Len(t, tiles, 10)
	for _, tile := range tiles {
		cfg, _, err := image.DecodeConfig(bytes.NewReader(tile))
		require.NoError(t, err)
		require.Equal(t, 100, cfg.Width)
		require.Equal(t, 100, cfg.Height)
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
