package imaging_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/stretchr/testify/require"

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

	st, err := c.Sticker(ctx, data)
	require.NoError(t, err)
	cfg, err := png.DecodeConfig(bytes.NewReader(st))
	require.NoError(t, err)
	require.Equal(t, 512, cfg.Width)
	require.Equal(t, 384, cfg.Height)

	tiles, err := c.Tiles(ctx, data, stickerbot.Grid{Cols: 4, Rows: 3})
	require.NoError(t, err)
	require.Len(t, tiles, 12)
}

func TestConverterErrors(t *testing.T) {
	t.Parallel()
	c := imaging.Converter{}
	_, err := c.Sticker(context.Background(), []byte("%PDF-1.7"))
	require.ErrorIs(t, err, stickerbot.ErrUnsupportedImage)
	_, _, err = c.Size(context.Background(), []byte("nope"))
	require.ErrorIs(t, err, stickerbot.ErrUnsupportedImage)
}

func TestConverterSizeOversizedImage(t *testing.T) {
	data := pngOf(t, 1, 1)
	binary.BigEndian.PutUint32(data[16:20], 5001)
	binary.BigEndian.PutUint32(data[20:24], 5000)
	binary.BigEndian.PutUint32(data[29:33], crc32.ChecksumIEEE(data[12:29]))
	_, _, err := (imaging.Converter{}).Size(t.Context(), data)
	require.ErrorIs(t, err, stickerbot.ErrImageTooLarge)
}
