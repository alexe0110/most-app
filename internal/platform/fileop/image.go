package fileop

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"github.com/alexe0110/most-app/internal/platform/convert"
)

var (
	// ErrTooManyPhotos means more than MaxPhotos photos for one PDF.
	ErrTooManyPhotos = errors.New("fileop: too many photos")
	// ErrNoGain means compressing cannot help: the image already fits the limit,
	// or the result is not smaller than the source.
	ErrNoGain = errors.New("fileop: compression gives no gain")
)

// PhotosToPDF puts each photo on its own page, in order. Photos over
// MaxPhotosBytes together are convert.ErrFileTooLarge.
func PhotosToPDF(ctx context.Context, photos [][]byte) (Result, error) {
	if len(photos) > MaxPhotos {
		return Result{}, ErrTooManyPhotos
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	data, err := convert.ImagesToPDF(ctx, photos)
	if err != nil {
		return Result{}, err
	}
	return Result{Data: data, Pages: len(photos)}, nil
}

// Compress re-encodes an image to fit maxBytes, or returns ErrNoGain. When the
// limit is out of reach the result is the smallest image the engine could make:
// compare its size with maxBytes.
func Compress(ctx context.Context, img []byte, maxBytes int, format convert.Format) (Result, error) {
	if len(img) <= maxBytes {
		return Result{}, ErrNoGain
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	data, err := convert.Compress(ctx, img, maxBytes, format)
	if err != nil {
		return Result{}, err
	}
	if len(data) >= len(img) {
		return Result{}, ErrNoGain
	}
	return imageResult(data), nil
}

// ToJPG converts an image to JPEG.
func ToJPG(ctx context.Context, img []byte) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	data, err := convert.ToJPEG(ctx, img)
	if err != nil {
		return Result{}, err
	}
	return imageResult(data), nil
}

// SupportedImageMIME reports whether images of this MIME type can be decoded.
func SupportedImageMIME(mime string) bool {
	switch mime {
	case "image/jpeg", "image/jpg", "image/png", "image/webp":
		return true
	default:
		return false
	}
}

// KnownUndecodableImage reports an image format the bots recognize but can't
// decode: HEIC/HEIF/AVIF, by MIME type or, when the MIME is missing or generic, by
// the extension of the file name. False does not mean the file is supported: that
// is SupportedImageMIME.
func KnownUndecodableImage(mime, name string) bool {
	switch mime {
	case "image/heic", "image/heif", "image/heic-sequence", "image/heif-sequence", "image/avif":
		return true
	case "", "application/octet-stream":
		switch strings.ToLower(filepath.Ext(name)) {
		case ".heic", ".heif", ".avif":
			return true
		}
	}
	return false
}
