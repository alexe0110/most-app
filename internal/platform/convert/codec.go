package convert

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"

	"golang.org/x/image/draw"

	// JPEG, PNG and WEBP decoders; other formats (HEIC, GIF, …) fail to decode.
	_ "image/jpeg"
	_ "image/png"

	// WEBP decoder, registered for image.Decode.
	_ "golang.org/x/image/webp"
)

const (
	minQuality    = 10
	maxQuality    = 95
	scaleFactor   = 0.8 // each step keeps 80% of the size
	maxScaleSteps = 12
	minDimension  = 32 // don't shrink below this
)

// ImageSize reads the pixel size of a JPEG, PNG or WEBP from its header, without
// decoding the picture. ok is false for any other or unreadable data.
func ImageSize(data []byte) (width, height int, ok bool) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return 0, 0, false
	}
	return cfg.Width, cfg.Height, true
}

// UprightSize is ImageSize as the picture is shown: a JPEG whose EXIF
// orientation turns it on its side (5 to 8) has width and height swapped, as
// the decoders of this package return it.
func UprightSize(data []byte) (width, height int, err error) {
	w, h, ok := ImageSize(data)
	if !ok {
		return 0, 0, ErrUnsupportedFormat
	}
	if w > maxPixels/h {
		return 0, 0, ErrImageTooLarge
	}
	if _, format, err := image.DecodeConfig(bytes.NewReader(data)); err == nil && format == "jpeg" && exifOrientation(data) >= 5 {
		return h, w, nil
	}
	return w, h, nil
}

// decodeUpright decodes bytes, checks the pixel limit, and applies EXIF
// rotation. A decode failure (e.g. HEIC) maps to ErrUnsupportedFormat.
func decodeUpright(data []byte) (image.Image, error) {
	if len(data) > MaxInputBytes {
		return nil, ErrFileTooLarge
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, ErrUnsupportedFormat
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxPixels/cfg.Height {
		return nil, ErrImageTooLarge
	}

	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, ErrUnsupportedFormat
	}

	orientation := 1
	if format == "jpeg" {
		orientation = exifOrientation(data)
	}
	return applyOrientation(img, orientation), nil
}

// compressJPEG picks the best quality that fits; if the lowest still overflows,
// it scales down step by step and returns the smallest it managed.
func compressJPEG(ctx context.Context, img image.Image, maxBytes int) ([]byte, error) {
	best, err := fitJPEGQuality(img, maxBytes)
	if err != nil {
		return nil, err
	}
	if len(best) <= maxBytes {
		return best, nil
	}

	cur := img
	for step := 0; step < maxScaleSteps && !tooSmall(cur); step++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		cur = scaleDown(cur, scaleFactor)
		candidate, err := fitJPEGQuality(cur, maxBytes)
		if err != nil {
			return nil, err
		}
		best = candidate
		if len(candidate) <= maxBytes {
			return candidate, nil
		}
	}
	return best, nil
}

// fitJPEGQuality binary-searches for the highest quality that fits maxBytes.
// If even minQuality overflows, it returns that (smallest at this size).
func fitJPEGQuality(img image.Image, maxBytes int) ([]byte, error) {
	floor, err := encodeJPEG(img, minQuality)
	if err != nil {
		return nil, err
	}
	if len(floor) > maxBytes {
		return floor, nil
	}

	fit := floor
	lo, hi := minQuality+1, maxQuality
	for lo <= hi {
		mid := (lo + hi) / 2
		enc, err := encodeJPEG(img, mid)
		if err != nil {
			return nil, err
		}
		if len(enc) <= maxBytes {
			fit = enc
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return fit, nil
}

// compressPNG scales the image down until it fits maxBytes. PNG is lossless, so
// size is the only lever.
func compressPNG(ctx context.Context, img image.Image, maxBytes int) ([]byte, error) {
	best, err := encodePNG(img)
	if err != nil {
		return nil, err
	}
	if len(best) <= maxBytes {
		return best, nil
	}

	cur := img
	for step := 0; step < maxScaleSteps && !tooSmall(cur); step++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		cur = scaleDown(cur, scaleFactor)
		candidate, err := encodePNG(cur)
		if err != nil {
			return nil, err
		}
		best = candidate
		if len(candidate) <= maxBytes {
			return candidate, nil
		}
	}
	return best, nil
}

// flattenOnWhite composites a transparent image onto white: JPEG has no alpha,
// and dropping it would turn transparent pixels black. Opaque images are
// returned as is.
func flattenOnWhite(img image.Image) image.Image {
	if o, ok := img.(interface{ Opaque() bool }); ok && o.Opaque() {
		return img
	}
	b := img.Bounds()
	dst := image.NewRGBA(b)
	draw.Draw(dst, b, image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(dst, b, img, b.Min, draw.Over)
	return dst
}

func encodeJPEG(img image.Image, quality int) ([]byte, error) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, flattenOnWhite(img), &jpeg.Options{Quality: quality}); err != nil {
		return nil, fmt.Errorf("encode jpeg: %w", err)
	}
	return buf.Bytes(), nil
}

func encodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("encode png: %w", err)
	}
	return buf.Bytes(), nil
}

// scaleDown resizes img by factor with a high-quality kernel.
func scaleDown(img image.Image, factor float64) image.Image {
	b := img.Bounds()
	w := max(int(float64(b.Dx())*factor), 1)
	h := max(int(float64(b.Dy())*factor), 1)
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Over, nil)
	return dst
}

// tooSmall reports that img is too small to shrink further.
func tooSmall(img image.Image) bool {
	b := img.Bounds()
	return b.Dx() <= minDimension || b.Dy() <= minDimension
}
