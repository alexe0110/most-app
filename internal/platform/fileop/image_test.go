package fileop

import (
	"bytes"
	"image"
	"image/jpeg"
	"math/rand"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/convert"
)

// testJPEG is a w×h picture of random pixels: noise encodes large, so there is
// something to compress.
func testJPEG(t testing.TB, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	rng := rand.New(rand.NewSource(1))
	for i := range img.Pix {
		img.Pix[i] = byte(rng.Intn(256))
		if i%4 == 3 {
			img.Pix[i] = 0xFF // opaque
		}
	}
	var out bytes.Buffer
	require.NoError(t, jpeg.Encode(&out, img, &jpeg.Options{Quality: 95}))
	return out.Bytes()
}

// hugeWebP is a few bytes claiming a picture of 16384×16384.
func hugeWebP(t testing.TB) []byte {
	t.Helper()
	data := fixture(t, "tiny.webp")
	copy(data[21:], []byte{0xFF, 0xFF, 0xFF, 0x0F}) // the size bits of the VP8L header
	return data
}

func TestPhotosToPDF(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		photos [][]byte
		want   []float64 // width to height of the picture on each page
	}{
		{"one", [][]byte{testJPEG(t, 80, 40)}, []float64{2}},
		{"every page keeps its place and aspect", [][]byte{testJPEG(t, 40, 80), testJPEG(t, 80, 40), testJPEG(t, 90, 30), testJPEG(t, 50, 50)},
			[]float64{0.5, 2, 3, 1}},
		{"mixed formats", [][]byte{testJPEG(t, 80, 40), fixture(t, "tiny.webp")}, []float64{2, 1}},
		{"at the limit", slices.Repeat([][]byte{testJPEG(t, 80, 40)}, MaxPhotos), slices.Repeat([]float64{2}, MaxPhotos)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			res, err := PhotosToPDF(t.Context(), tt.photos)

			require.NoError(t, err)
			require.InDeltaSlice(t, tt.want, pictureAspects(t, res.Data), 0.01)
			require.Equal(t, len(tt.photos), res.Pages)
			require.Zero(t, res.Width)
			require.Zero(t, res.Height)
		})
	}
}

func TestPhotosToPDF_errors(t *testing.T) {
	t.Parallel()
	half := make([]byte, MaxPhotosBytes/2+1)
	tests := []struct {
		name   string
		photos [][]byte
		want   error
	}{
		{"none", nil, convert.ErrNoImages},
		{"too many", slices.Repeat([][]byte{testJPEG(t, 8, 8)}, MaxPhotos+1), ErrTooManyPhotos},
		{"too large together", [][]byte{half, half}, convert.ErrFileTooLarge},
		{"not an image", [][]byte{testJPEG(t, 8, 8), []byte("plain text")}, convert.ErrUnsupportedFormat},
		{"too many pixels", [][]byte{hugeWebP(t)}, convert.ErrImageTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			res, err := PhotosToPDF(t.Context(), tt.photos)

			require.ErrorIs(t, err, tt.want)
			require.Empty(t, res)
		})
	}
}

func TestCompress(t *testing.T) {
	t.Parallel()
	photo := testJPEG(t, 200, 100)
	tests := []struct {
		name     string
		maxBytes int
		format   convert.Format
		wantType convert.FileType
		over     bool // the best effort stays above the limit
		scaled   bool // quality alone was not enough
	}{
		{"jpeg by quality", len(photo) - 1, convert.JPEG, convert.FileJPEG, false, false},
		{"jpeg by size", 2_000, convert.JPEG, convert.FileJPEG, false, true},
		{"png", 20_000, convert.PNG, convert.FilePNG, false, true},
		{"limit out of reach", 100, convert.JPEG, convert.FileJPEG, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			res, err := Compress(t.Context(), photo, tt.maxBytes, tt.format)

			require.NoError(t, err)
			require.Less(t, len(res.Data), len(photo))
			require.Equal(t, tt.over, len(res.Data) > tt.maxBytes)
			typ, _ := convert.DetectType(res.Data)
			require.Equal(t, tt.wantType, typ)
			cfg, _, err := image.DecodeConfig(bytes.NewReader(res.Data))
			require.NoError(t, err)
			require.Equal(t, []int{cfg.Width, cfg.Height}, []int{res.Width, res.Height})
			require.Equal(t, tt.scaled, res.Width < 200)
			require.InDelta(t, 2, float64(res.Width)/float64(res.Height), 0.1, "aspect kept")
			require.Zero(t, res.Pages)
		})
	}
}

func TestCompress_errors(t *testing.T) {
	t.Parallel()
	photo := testJPEG(t, 64, 48)
	// 32 pixels high is not scaled down any more, so compressing this again changes nothing.
	smallest, err := convert.Compress(t.Context(), testJPEG(t, 64, 32), 1, convert.PNG)
	require.NoError(t, err)
	tests := []struct {
		name     string
		img      []byte
		maxBytes int
		format   convert.Format
		want     error
	}{
		{"already fits", photo, len(photo), convert.JPEG, ErrNoGain},
		{"a fitting file is not even read", []byte("plain text"), 100, convert.JPEG, ErrNoGain},
		{"result is larger than the source", fixture(t, "tiny.webp"), 10, convert.JPEG, ErrNoGain},
		{"result is as large as the source", smallest, 1, convert.PNG, ErrNoGain},
		{"not an image", []byte("plain text"), 5, convert.JPEG, convert.ErrUnsupportedFormat},
		{"too many pixels", hugeWebP(t), 10, convert.JPEG, convert.ErrImageTooLarge},
		{"no limit", photo, 0, convert.JPEG, convert.ErrInvalidTarget},
		{"unknown output format", photo, 100, "gif", convert.ErrInvalidFormat},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			res, err := Compress(t.Context(), tt.img, tt.maxBytes, tt.format)

			require.ErrorIs(t, err, tt.want)
			require.Empty(t, res)
		})
	}
}

func TestToJPG(t *testing.T) {
	t.Parallel()
	turnedW, turnedH, err := convert.UprightSize(fixture(t, "gps.jpg"))
	require.NoError(t, err)
	tests := []struct {
		name          string
		img           []byte
		width, height int
		want          error
	}{
		{"webp", fixture(t, "tiny.webp"), 1, 1, nil},
		{"a photo on its side is turned upright", fixture(t, "gps.jpg"), turnedW, turnedH, nil},
		{"not an image", []byte("plain text"), 0, 0, convert.ErrUnsupportedFormat},
		{"too many pixels", hugeWebP(t), 0, 0, convert.ErrImageTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			res, err := ToJPG(t.Context(), tt.img)

			if tt.want != nil {
				require.ErrorIs(t, err, tt.want)
				require.Empty(t, res)
				return
			}
			require.NoError(t, err)
			typ, _ := convert.DetectType(res.Data)
			require.Equal(t, convert.FileJPEG, typ)
			require.Equal(t, []int{tt.width, tt.height}, []int{res.Width, res.Height})
			require.Zero(t, res.Pages)
		})
	}
}

func TestImageSupport(t *testing.T) {
	t.Parallel()
	const generic = "application/octet-stream"
	tests := []struct {
		name        string
		mime, file  string
		supported   bool
		undecodable bool // known, but can't be decoded
	}{
		{"jpeg", "image/jpeg", "a.jpg", true, false},
		{"jpg", "image/jpg", "a.jpg", true, false},
		{"png", "image/png", "a.png", true, false},
		{"webp", "image/webp", "a.webp", true, false},
		{"heic", "image/heic", "a", false, true},
		{"heif", "image/heif", "a", false, true},
		{"heic sequence", "image/heic-sequence", "a", false, true},
		{"heif sequence", "image/heif-sequence", "a", false, true},
		{"avif", "image/avif", "a", false, true},
		{"heic by extension", generic, "IMG_1.HEIC", false, true},
		{"heif by extension", "", "a.heif", false, true},
		{"avif by extension", "", "a.avif", false, true},
		{"the type wins over the extension", "image/png", "a.heic", true, false},
		{"generic file", generic, "a.jpg", false, false},
		{"gif", "image/gif", "a.gif", false, false},
		{"pdf", "application/pdf", "a.pdf", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tt.supported, SupportedImageMIME(tt.mime))
			require.Equal(t, tt.undecodable, KnownUndecodableImage(tt.mime, tt.file))
		})
	}
}
