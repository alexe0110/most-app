package convert

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"

	"github.com/go-pdf/fpdf"
)

// Format is the output encoding Compress produces.
type Format string

// Output formats for Compress.
const (
	JPEG Format = "jpeg"
	PNG  Format = "png"
)

// MaxPixels is the largest picture taken, a guard against decompression bombs (a
// tiny file claiming huge dimensions). 25 Mpx covers current phone cameras, and a
// decoded RGBA frame of that size is about 100 MB.
const MaxPixels = 25_000_000

// Sentinel errors; callers map them to user messages with errors.Is.
var (
	ErrNoImages          = errors.New("convert: no images")
	ErrUnsupportedFormat = errors.New("convert: unsupported image format")
	ErrImageTooLarge     = errors.New("convert: image exceeds pixel limit")
	ErrInvalidFormat     = errors.New("convert: invalid output format")
	ErrInvalidTarget     = errors.New("convert: target size must be positive")
)

// A4 page and margin, in millimetres.
const (
	a4WidthMM  = 210.0
	a4HeightMM = 297.0
	marginMM   = 10.0

	pdfJPEGQuality = 85
)

// ImagesToPDF puts each image on its own A4 page: centred, scaled to the
// margins, aspect kept, EXIF rotation applied. Page order follows the input.
func ImagesToPDF(ctx context.Context, images [][]byte) ([]byte, error) {
	if len(images) == 0 {
		return nil, ErrNoImages
	}
	total := 0
	for _, img := range images {
		if len(img) > MaxInputBytes-total {
			return nil, ErrFileTooLarge
		}
		total += len(img)
	}
	if len(images) > MaxPDFPages {
		return nil, ErrPDFTooManyPages
	}
	return runBytes(ctx, func(ctx context.Context) ([]byte, error) { return imagesToPDF(ctx, images) })
}

func imagesToPDF(ctx context.Context, images [][]byte) ([]byte, error) {
	pdf := fpdf.New("P", "mm", "A4", "")
	pdf.SetMargins(marginMM, marginMM, marginMM)

	encodedBytes := 0
	for i, raw := range images {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		img, err := decodeUpright(raw)
		if err != nil {
			return nil, fmt.Errorf("image %d: %w", i+1, err)
		}

		jpg, err := encodeJPEG(img, pdfJPEGQuality)
		if err != nil {
			return nil, fmt.Errorf("encode image %d: %w", i+1, err)
		}
		if len(jpg) > MaxOutputBytes-encodedBytes {
			return nil, ErrOutputTooLarge
		}
		encodedBytes += len(jpg)
		enc := bytes.NewReader(jpg)

		name := "img" + strconv.Itoa(i)
		pdf.RegisterImageOptionsReader(name, fpdf.ImageOptions{ImageType: "JPG"}, enc)
		pdf.AddPage()
		w, h := fitWithin(img.Bounds().Dx(), img.Bounds().Dy(), a4WidthMM-2*marginMM, a4HeightMM-2*marginMM)
		pdf.ImageOptions(name, (a4WidthMM-w)/2, (a4HeightMM-h)/2, w, h, false, fpdf.ImageOptions{ImageType: "JPG"}, 0, "")
	}

	var out outputBuffer
	if err := pdf.Output(&out); err != nil {
		return nil, fmt.Errorf("render pdf: %w", err)
	}
	return out.Bytes(), nil
}

// fitWithin scales a wPx×hPx image to fit availW×availH (mm), keeping aspect.
func fitWithin(wPx, hPx int, availW, availH float64) (w, h float64) {
	scale := math.Min(availW/float64(wPx), availH/float64(hPx))
	return float64(wPx) * scale, float64(hPx) * scale
}

// toJPEGQuality is the quality of a plain format conversion: visually lossless
// without the size of the original.
const toJPEGQuality = 90

// ToJPEG converts a JPEG, PNG or WEBP image to JPEG at fixed quality, applying
// EXIF rotation.
func ToJPEG(ctx context.Context, img []byte) ([]byte, error) {
	return runBytes(ctx, func(context.Context) ([]byte, error) {
		src, err := decodeUpright(img)
		if err != nil {
			return nil, err
		}
		return encodeJPEG(src, toJPEGQuality)
	})
}

// Compress re-encodes img to fit maxBytes in the given format. If the target is
// out of reach it returns the smallest it could make, so the caller can check
// the size and tell the user how far it got.
func Compress(ctx context.Context, img []byte, maxBytes int, format Format) ([]byte, error) {
	if maxBytes <= 0 {
		return nil, ErrInvalidTarget
	}
	if format != JPEG && format != PNG {
		return nil, ErrInvalidFormat
	}
	return runBytes(ctx, func(ctx context.Context) ([]byte, error) {
		src, err := decodeUpright(img)
		if err != nil {
			return nil, err
		}
		if format == JPEG {
			return compressJPEG(ctx, src, maxBytes)
		}
		return compressPNG(ctx, src, maxBytes)
	})
}

// runBytes runs an operation that produces bytes under the shared cap. The result
// is read only after run reported success, when fn is known to be finished.
func runBytes(ctx context.Context, fn func(ctx context.Context) ([]byte, error)) ([]byte, error) {
	var out []byte
	err := run(ctx, func(ctx context.Context) (err error) {
		out, err = fn(ctx)
		return err
	})
	if err != nil {
		return nil, err
	}
	if len(out) > MaxOutputBytes {
		return nil, ErrOutputTooLarge
	}
	return out, nil
}
