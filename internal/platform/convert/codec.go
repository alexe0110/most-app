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

	// Image decoding is restricted by signature, independently of the registry.
	_ "golang.org/x/image/webp"
)

const (
	minQuality    = 10
	maxQuality    = 95
	maxScaleSteps = 12
	minDimension  = 32 // don't shrink below this

	// Each step keeps 4/5 of the size. A fraction, so that a strip of scaleTo rows of the
	// copy is made of exactly scaleFrom rows of the picture.
	scaleTo, scaleFrom = 4, 5
	// stripRows and stripMargin are rows of the copy, multiples of scaleTo: how many of
	// them scaleDown makes at a time, and how many more on each side give the kernel all
	// the rows it looks at (its support is 2).
	stripRows, stripMargin = 64, 4
)

// maxKernelScratch bounds the memory of the scaling kernel on top of the pictures.
const maxKernelScratch = 128 << 20

// ImageSize reads the pixel size of a JPEG, PNG or WEBP from its header, without
// decoding the picture. ok is false for any other or unreadable data.
func ImageSize(data []byte) (width, height int, ok bool) {
	cfg, _, err := rasterConfig(data)
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return 0, 0, false
	}
	return cfg.Width, cfg.Height, true
}

// UprightSize is ImageSize as the picture is shown: a JPEG whose EXIF
// orientation turns it on its side (5 to 8) has width and height swapped, as
// the decoders of this package return it.
func UprightSize(data []byte) (width, height int, err error) {
	cfg, typ, err := boundedRasterConfig(data)
	if err != nil {
		return 0, 0, err
	}
	if typ == FileJPEG && exifOrientation(data) >= 5 {
		return cfg.Height, cfg.Width, nil
	}
	return cfg.Width, cfg.Height, nil
}

func rasterConfig(data []byte) (image.Config, FileType, error) {
	typ, ok := detectRasterType(data)
	if !ok {
		return image.Config{}, "", ErrUnsupportedFormat
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || format != string(typ) {
		return image.Config{}, "", ErrUnsupportedFormat
	}
	return cfg, typ, nil
}

func boundedRasterConfig(data []byte) (image.Config, FileType, error) {
	if len(data) > MaxInputBytes {
		return image.Config{}, "", ErrFileTooLarge
	}
	cfg, typ, err := rasterConfig(data)
	if err != nil {
		return image.Config{}, "", err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > MaxPixels/cfg.Height {
		return image.Config{}, "", ErrImageTooLarge
	}
	return cfg, typ, nil
}

// decodeUpright verifies the format and size before decoding and applying EXIF.
func decodeUpright(data []byte) (image.Image, error) {
	_, typ, err := boundedRasterConfig(data)
	if err != nil {
		return nil, err
	}
	img, format, err := image.Decode(bytes.NewReader(data))
	if err != nil || format != string(typ) {
		return nil, ErrUnsupportedFormat
	}

	orientation := 1
	if typ == FileJPEG {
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
		cur = scaleDown(cur)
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
	img = flatten(img, color.White) // once: a copy for every quality would be another picture in memory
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

// compressPNG scales the image down until it fits maxBytes and returns the smallest it
// managed if it never does. PNG is lossless, so size is the only lever.
func compressPNG(ctx context.Context, img image.Image, maxBytes int) ([]byte, error) {
	for step := 0; step < maxScaleSteps && !tooSmall(img); step++ {
		quick, err := encodePNGLevel(img, png.DefaultCompression)
		if err != nil {
			return nil, err
		}
		noisy := isNoisy(img, len(quick))
		if noisy && len(quick) <= maxBytes {
			return quick, nil // the same pixels: the best level would only take many times longer
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !noisy || (pixelCount(img) <= maxNoisyBest && len(quick) <= maxBytes+maxBytes/2) { // beyond that the best level does not get there
			out, err := encodePNG(img)
			if err != nil || len(out) <= maxBytes {
				return out, err
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		img = scaleDown(img)
	}
	return encodePNG(img)
}

// maxNoisyBest is the largest noisy picture, in pixels, worth the best level. It takes
// seconds per 10 Mpx of noise and saves less than the next step down does, so a larger one
// would run out of the operation's time instead of coming out a step smaller.
const maxNoisyBest = 4_000_000

func pixelCount(img image.Image) int { return img.Bounds().Dx() * img.Bounds().Dy() }

// isNoisy reports by the size of its quick encoding that img is a photo or a scan. The
// best level takes many times longer on it and saves at most a third. Flat graphics, under
// a third of a byte per pixel, can shrink several times more and are quick to encode.
func isNoisy(img image.Image, quick int) bool { return quick >= pixelCount(img)/3 }

// flatten composites a transparent image onto an opaque color: JPEG has no alpha,
// and dropping it would turn transparent pixels black. Opaque images are
// returned as is.
func flatten(img image.Image, back color.Color) image.Image {
	if isOpaque(img) {
		return img
	}
	b := img.Bounds()
	dst := image.NewRGBA(b)
	draw.Draw(dst, b, image.NewUniform(back), image.Point{}, draw.Src)
	draw.Draw(dst, b, img, b.Min, draw.Over)
	return dst
}

// isOpaque reports that img says it has no transparent pixels.
func isOpaque(img image.Image) bool {
	o, ok := img.(interface{ Opaque() bool })
	return ok && o.Opaque()
}

func encodeJPEG(img image.Image, quality int) ([]byte, error) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, flatten(img, color.White), &jpeg.Options{Quality: quality}); err != nil {
		return nil, fmt.Errorf("encode jpeg: %w", err)
	}
	return buf.Bytes(), nil
}

func encodePNG(img image.Image) ([]byte, error) { return encodePNGLevel(img, png.BestCompression) }

func encodePNGLevel(img image.Image, level png.CompressionLevel) ([]byte, error) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: level}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("encode png: %w", err)
	}
	return buf.Bytes(), nil
}

// boundedScaler is the high-quality kernel when its scratch memory is bounded, and
// otherwise a scaler that needs none.
func boundedScaler(sw, sh, dw, dh int) draw.Scaler {
	// CatmullRom uses a [4]float64 intermediate pixel for every source row
	// and destination column. Its support of 2 needs at most 4*max(src,dst)+
	// 2*dst contributions per axis (16 bytes each) and a 24-byte source
	// entry per destination coordinate on 64-bit platforms. Even with a
	// bounded pixel count, long narrow images can exhaust these buffers.
	// The supported dimensions make these uint64 products overflow-safe.
	tmp := 32 * uint64(dw) * uint64(sh)
	dstAxes := uint64(dw) + uint64(dh)
	contributions := 4*(uint64(max(sw, dw))+uint64(max(sh, dh))) + 2*dstAxes
	if tmp+16*contributions+24*dstAxes > maxKernelScratch {
		return draw.ApproxBiLinear
	}
	return draw.CatmullRom
}

// scaleDown makes a copy of img one step smaller. The kernel holds the full height of
// what it scales in floating point, 640 MB for a 25 Mpx photo, so a large picture is
// scaled in strips. Text stays as sharp as in one piece, which a cheaper scaler blurs.
func scaleDown(img image.Image) image.Image {
	b := img.Bounds()
	w, h := max(b.Dx()*scaleTo/scaleFrom, 1), max(b.Dy()*scaleTo/scaleFrom, 1)
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	rows, scaler := h, boundedScaler(b.Dx(), b.Dy(), w, h)
	if scaler != draw.Scaler(draw.CatmullRom) {
		rows = stripRows
		tallest := 2 * (stripRows + stripMargin)
		scaler = boundedScaler(b.Dx(), tallest*scaleFrom/scaleTo, w, tallest)
	}
	scaleStrips(dst, img, rows, scaler)
	return dst
}

// scaleStrips fills dst, img one step smaller, by strips of rows, a multiple of scaleTo.
// The last strip is up to twice as tall: it also takes the fraction of a row that is left.
func scaleStrips(dst *image.RGBA, img image.Image, rows int, scaler draw.Scaler) {
	b, w, h := img.Bounds(), dst.Rect.Dx(), dst.Rect.Dy()
	for y := 0; y < h; y += rows {
		if h-y < 2*rows {
			rows = h - y
		}
		top, bottom := max(y-stripMargin, 0), y+rows+stripMargin
		from, to := top*scaleFrom/scaleTo, bottom*scaleFrom/scaleTo
		if bottom >= h {
			bottom, to = h, b.Dy()
		}
		strip := dst.SubImage(image.Rect(0, y, w, y+rows)).(*image.RGBA)
		src := image.Rect(b.Min.X, b.Min.Y+from, b.Max.X, b.Min.Y+to)
		scaler.Scale(strip, image.Rect(0, top, w, bottom), img, src, draw.Over, nil)
	}
}

// tooSmall reports that img is too small to shrink further.
func tooSmall(img image.Image) bool {
	b := img.Bounds()
	return b.Dx() <= minDimension || b.Dy() <= minDimension
}
