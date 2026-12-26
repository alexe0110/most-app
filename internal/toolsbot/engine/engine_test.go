package engine

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"math/rand"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/fileop"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

// noise is a w×h JPEG that compresses badly, so there is something to gain.
func noise(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, w, h))
	rng := rand.New(rand.NewSource(1))
	for i := range img.Pix {
		img.Pix[i] = byte(rng.Intn(256))
	}
	var out bytes.Buffer
	require.NoError(t, jpeg.Encode(&out, img, &jpeg.Options{Quality: 95}))
	return out.Bytes()
}

func TestConverter(t *testing.T) {
	webp, err := os.ReadFile("../../platform/convert/testdata/tiny.webp")
	require.NoError(t, err)
	photo := noise(t, 400, 200)
	target := len(photo) / 2

	pdf, err := Converter{}.PhotosToPDF(t.Context(), [][]byte{photo, webp})
	require.NoError(t, err)
	require.Equal(t, 2, pdf.Pages)
	pages, err := fileop.PageCount(t.Context(), pdf.Data)
	require.NoError(t, err)
	require.Equal(t, 2, pages)

	small, err := Converter{}.Compress(t.Context(), photo, target)
	require.NoError(t, err)
	require.LessOrEqual(t, len(small.Data), target)
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(small.Data))
	require.NoError(t, err)
	require.Equal(t, 2*cfg.Height, cfg.Width, "the proportions stay")

	jpg, err := Converter{}.ToJPG(t.Context(), webp)
	require.NoError(t, err)
	w, h, ok := convert.ImageSize(webp)
	require.True(t, ok)
	cfg, err = jpeg.DecodeConfig(bytes.NewReader(jpg.Data))
	require.NoError(t, err)
	require.Equal(t, []int{w, h}, []int{cfg.Width, cfg.Height})
	require.Zero(t, jpg.Pages)
}

func TestConverter_errors(t *testing.T) {
	photo := noise(t, 40, 20)
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	tests := []struct {
		name string
		run  func() (toolsbot.File, error)
		want error
	}{
		{"not an image", func() (toolsbot.File, error) { return Converter{}.ToJPG(t.Context(), []byte("text")) }, toolsbot.ErrUnsupported},
		{"one of the photos is broken", func() (toolsbot.File, error) {
			return Converter{}.PhotosToPDF(t.Context(), [][]byte{photo, photo[:len(photo)/2]})
		}, toolsbot.ErrUnsupported},
		{"it fits already", func() (toolsbot.File, error) { return Converter{}.Compress(t.Context(), photo, 1<<20) }, toolsbot.ErrNoGain},
		{"too large together", func() (toolsbot.File, error) {
			half := make([]byte, fileop.MaxPhotosBytes/2+1)
			return Converter{}.PhotosToPDF(t.Context(), [][]byte{half, half})
		}, toolsbot.ErrFileTooLarge},
		{"the time is up", func() (toolsbot.File, error) { return Converter{}.ToJPG(canceled, photo) }, toolsbot.ErrTimeout},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.run()
			require.ErrorIs(t, err, tt.want)
			require.Empty(t, got)
		})
	}
	require.ErrorIs(t, domainErr(convert.ErrImageTooLarge), toolsbot.ErrImageTooLarge)
	require.ErrorIs(t, domainErr(convert.ErrOutputTooLarge), toolsbot.ErrResultTooLarge)
	other := errors.New("other")
	require.Equal(t, other, domainErr(other))
}
