package imaging_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/image/tiff"

	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/imaging"
)

func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range w {
		img.Set(i, i%h, color.NRGBA{G: 200, A: 255})
	}
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func TestConverter(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := imaging.Converter{}
	data := pngOf(t, 640, 480)

	w, h, err := c.Size(ctx, data)
	require.NoError(t, err)
	require.Equal(t, []int{640, 480}, []int{w, h})

	st, err := c.Sticker(ctx, data, stickerbot.Style{})
	require.NoError(t, err)
	cfg, err := png.DecodeConfig(bytes.NewReader(st))
	require.NoError(t, err)
	require.Equal(t, 512, cfg.Width)
	require.Equal(t, 384, cfg.Height)

	preview, err := c.Flatten(ctx, st, stickerbot.Style{})
	require.NoError(t, err)
	require.True(t, preview.Transparent)
	cfg, err = png.DecodeConfig(bytes.NewReader(preview.PNG))
	require.NoError(t, err)
	require.Equal(t, []int{512, 384}, []int{cfg.Width, cfg.Height})

	tiles, err := c.Tiles(ctx, data, stickerbot.Grid{Cols: 4, Rows: 3})
	require.NoError(t, err)
	require.Len(t, tiles, 12)

	mosaic, transparent, err := c.TilesPreview(ctx, data, stickerbot.Grid{Cols: 4, Rows: 3})
	require.NoError(t, err)
	require.True(t, transparent)
	cfg, err = png.DecodeConfig(bytes.NewReader(mosaic))
	require.NoError(t, err)
	require.Equal(t, []int{400, 300}, []int{cfg.Width, cfg.Height})

	cover, err := c.Cover(ctx, data)
	require.NoError(t, err)
	require.LessOrEqual(t, len(cover), stickerbot.MaxCoverBytes)
	cfg, err = png.DecodeConfig(bytes.NewReader(cover))
	require.NoError(t, err)
	require.Equal(t, []int{100, 100}, []int{cfg.Width, cfg.Height})
}

func TestConverterErrors(t *testing.T) {
	t.Parallel()
	c := imaging.Converter{}
	img := image.NewNRGBA(image.Rect(0, 0, 4, 3))
	var g, tif, jpg bytes.Buffer
	require.NoError(t, gif.Encode(&g, img, nil))
	require.NoError(t, tiff.Encode(&tif, img, nil))
	require.NoError(t, jpeg.Encode(&jpg, img, nil))
	webp, err := os.ReadFile("../../platform/convert/testdata/tiny.webp")
	require.NoError(t, err)
	tests := []struct {
		name string
		data []byte
		want error
	}{
		{"jpeg", jpg.Bytes(), nil},
		{"png", pngOf(t, 4, 3), nil},
		{"webp", webp, nil},
		{"registered gif", g.Bytes(), stickerbot.ErrUnsupportedImage},
		{"registered tiff", tif.Bytes(), stickerbot.ErrUnsupportedImage},
		{"pdf", []byte("%PDF-1.7"), stickerbot.ErrUnsupportedImage},
		{"unknown", []byte("nope"), stickerbot.ErrUnsupportedImage},
		{"truncated jpeg", jpg.Bytes()[:5], stickerbot.ErrUnsupportedImage},
		{"truncated png", pngOf(t, 1, 1)[:10], stickerbot.ErrUnsupportedImage},
		{"truncated webp", webp[:12], stickerbot.ErrUnsupportedImage},
		{"too many bytes", make([]byte, convert.MaxInputBytes+1), stickerbot.ErrFileTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := c.Size(t.Context(), tt.data)
			require.ErrorIs(t, err, tt.want)
			_, err = c.Sticker(t.Context(), tt.data, stickerbot.Style{})
			require.ErrorIs(t, err, tt.want)
			_, err = c.Tiles(t.Context(), tt.data, stickerbot.Grid{Cols: 2, Rows: 1})
			require.ErrorIs(t, err, tt.want)
			_, _, err = c.TilesPreview(t.Context(), tt.data, stickerbot.Grid{Cols: 2, Rows: 1})
			require.ErrorIs(t, err, tt.want)
			_, err = c.Cover(t.Context(), tt.data)
			require.ErrorIs(t, err, tt.want)
			_, err = c.Flatten(t.Context(), tt.data, stickerbot.Style{})
			require.ErrorIs(t, err, tt.want)
		})
	}
}

// The user is asked for a shorter text, and hears which characters to leave out.
func TestConverterText(t *testing.T) {
	c := imaging.Converter{}
	_, err := c.Sticker(t.Context(), pngOf(t, 100, 100), stickerbot.Style{Text: "Достопримечательность"})
	require.ErrorIs(t, err, stickerbot.ErrTextDoesNotFit)
	missing, err := c.MissingGlyphs("Сәлем 🔥")
	require.NoError(t, err)
	require.Equal(t, []rune("ә🔥"), missing)
}

func TestConverterSizeOversizedImage(t *testing.T) {
	data := pngOf(t, 1, 1)
	binary.BigEndian.PutUint32(data[16:20], 5001)
	binary.BigEndian.PutUint32(data[20:24], 5000)
	binary.BigEndian.PutUint32(data[29:33], crc32.ChecksumIEEE(data[12:29]))
	_, _, err := (imaging.Converter{}).Size(t.Context(), data)
	require.ErrorIs(t, err, stickerbot.ErrImageTooLarge)
	_, err = (imaging.Converter{}).Sticker(t.Context(), data, stickerbot.Style{})
	require.ErrorIs(t, err, stickerbot.ErrImageTooLarge)
	_, err = (imaging.Converter{}).Tiles(t.Context(), data, stickerbot.Grid{Cols: 2, Rows: 1})
	require.ErrorIs(t, err, stickerbot.ErrImageTooLarge)
	_, _, err = (imaging.Converter{}).TilesPreview(t.Context(), data, stickerbot.Grid{Cols: 2, Rows: 1})
	require.ErrorIs(t, err, stickerbot.ErrImageTooLarge)
}

func TestConverterCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	c := imaging.Converter{}
	data := pngOf(t, 4, 3)
	_, _, err := c.Size(ctx, data)
	require.ErrorIs(t, err, context.Canceled)
	_, err = c.Sticker(ctx, data, stickerbot.Style{})
	require.ErrorIs(t, err, convert.ErrTimeout)
	_, err = c.Tiles(ctx, data, stickerbot.Grid{Cols: 2, Rows: 1})
	require.ErrorIs(t, err, convert.ErrTimeout)
	_, _, err = c.TilesPreview(ctx, data, stickerbot.Grid{Cols: 2, Rows: 1})
	require.ErrorIs(t, err, convert.ErrTimeout)
}
