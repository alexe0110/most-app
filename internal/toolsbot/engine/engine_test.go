package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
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
	webp := fixture(t, "tiny.webp")
	photo := noise(t, 400, 200)
	target := len(photo) / 2

	pdf, err := Converter{}.PhotosToPDF(t.Context(), [][]byte{photo, webp})
	require.NoError(t, err)
	require.Equal(t, 2, pdf.Pages)
	pages, err := fileop.PageCount(t.Context(), pdf.Data)
	require.NoError(t, err)
	require.Equal(t, 2, pages)

	small, err := Converter{}.Compress(t.Context(), photo, target, convert.JPEG)
	require.NoError(t, err)
	require.LessOrEqual(t, len(small.Data), target)
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(small.Data))
	require.NoError(t, err)
	require.Equal(t, 2*cfg.Height, cfg.Width, "the proportions stay")

	lossless, err := Converter{}.Compress(t.Context(), photo, target, convert.PNG)
	require.NoError(t, err)
	_, err = png.DecodeConfig(bytes.NewReader(lossless.Data))
	require.NoError(t, err)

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
		{"it fits already", func() (toolsbot.File, error) { return Converter{}.Compress(t.Context(), photo, 1<<20, convert.JPEG) }, toolsbot.ErrNoGain},
		{"too large together", func() (toolsbot.File, error) {
			half := make([]byte, fileop.MaxPhotosBytes/2+1)
			return Converter{}.PhotosToPDF(t.Context(), [][]byte{half, half})
		}, toolsbot.ErrFileTooLarge},
		{"not a PDF", func() (toolsbot.File, error) { return Converter{}.Rotate(t.Context(), []byte("text"), 90) }, toolsbot.ErrUnreadable},
		{"pages that are not there", func() (toolsbot.File, error) {
			return Converter{}.SelectPages(t.Context(), fixture(t, "word.pdf"), toolsbot.PageSelection{Range: "900", Keep: true})
		}, toolsbot.ErrBadInput},
		{"metadata of nothing known", func() (toolsbot.File, error) {
			got, err := Converter{}.Clean(t.Context(), []byte("text"))
			return got.File, err
		}, toolsbot.ErrUnsupported},
		{"the time is up", func() (toolsbot.File, error) { return Converter{}.ToJPG(canceled, photo) }, toolsbot.ErrTimeout},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.run()
			require.ErrorIs(t, err, tt.want)
			require.Empty(t, got)
		})
	}
}

// The domain gets its own error, and with it nothing a parser may have quoted.
func TestDomainErr(t *testing.T) {
	secret := errors.New("secret of the file")
	for engine, want := range map[error]error{
		convert.ErrImageTooLarge:     toolsbot.ErrImageTooLarge,
		convert.ErrPDFTooLarge:       toolsbot.ErrFileTooLarge,
		convert.ErrPDFTooManyPages:   toolsbot.ErrTooManyPages,
		convert.ErrPDFInvalid:        toolsbot.ErrUnreadable,
		convert.ErrPDFRestricted:     toolsbot.ErrRestricted,
		convert.ErrUnreadable:        toolsbot.ErrUnreadable,
		convert.ErrUnsupportedFormat: toolsbot.ErrUnsupported,
		convert.ErrEncrypted:         toolsbot.ErrEncrypted,
		convert.ErrBadRotation:       toolsbot.ErrBadInput,
		fileop.ErrOwnerPassword:      toolsbot.ErrOwnerPassword,
		// The cause is there too, but it is not what happened.
		fmt.Errorf("%w: %w", fileop.ErrCleanFailed, convert.ErrOutputTooLarge): toolsbot.ErrResultTooLarge,
		fmt.Errorf("%w: %w", fileop.ErrCleanFailed, convert.ErrUnreadable):     toolsbot.ErrCleanFailed,
		fmt.Errorf("%w: %w", fileop.ErrVerifyFailed, convert.ErrUnreadable):    toolsbot.ErrVerifyFailed,
		fileop.ErrStillDirty: toolsbot.ErrStillDirty,
		errors.New("other"):  errUnexpected,
	} {
		t.Run(engine.Error(), func(t *testing.T) {
			require.Equal(t, want, domainErr(fmt.Errorf("%w: %w", engine, secret)))
		})
	}
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("../../platform/convert/testdata/" + name)
	require.NoError(t, err)
	return data
}

func TestConverter_pdf(t *testing.T) {
	four := fixture(t, "pdf_ironpdf.pdf")
	n, err := Converter{}.PageCount(t.Context(), four)
	require.NoError(t, err)
	require.Equal(t, 4, n)
	tests := []struct {
		name  string
		run   func() (toolsbot.File, error)
		pages int
	}{
		{"rotate", func() (toolsbot.File, error) { return Converter{}.Rotate(t.Context(), four, 90) }, 4},
		{"keep", func() (toolsbot.File, error) {
			return Converter{}.SelectPages(t.Context(), four, toolsbot.PageSelection{Range: "1, 3", Keep: true})
		}, 2},
		{"remove", func() (toolsbot.File, error) {
			return Converter{}.SelectPages(t.Context(), four, toolsbot.PageSelection{Range: "2"})
		}, 3},
		{"merge", func() (toolsbot.File, error) { return Converter{}.Merge(t.Context(), [][]byte{four, four}) }, 8},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.run()
			require.NoError(t, err)
			require.Equal(t, tt.pages, got.Pages)
			counted, err := Converter{}.PageCount(t.Context(), got.Data)
			require.NoError(t, err)
			require.Equal(t, tt.pages, counted)
			require.False(t, got.SignatureLost)
		})
	}
}

func TestConverter_signatureLost(t *testing.T) {
	got, err := Converter{}.Rotate(t.Context(), fixture(t, "pdf_active.pdf"), 90)
	require.NoError(t, err)
	require.True(t, got.SignatureLost)
}

func TestConverter_metadata(t *testing.T) {
	dirty := fixture(t, "gps.jpg")
	found, err := Converter{}.Inspect(t.Context(), dirty)
	require.NoError(t, err)
	require.NoError(t, found.Refusal)
	require.Positive(t, found.FieldCount())

	cleaned, err := Converter{}.Clean(t.Context(), dirty)
	require.NoError(t, err)
	require.Equal(t, found.FieldCount(), cleaned.Before.FieldCount())
	require.True(t, cleaned.After.Clean())

	again, err := Converter{}.Inspect(t.Context(), cleaned.Data)
	require.NoError(t, err)
	require.Equal(t, toolsbot.ErrNothingToClean, again.Refusal)
	_, err = Converter{}.Clean(t.Context(), cleaned.Data)
	require.ErrorIs(t, err, toolsbot.ErrNothingToClean)
}
