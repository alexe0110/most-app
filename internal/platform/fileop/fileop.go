package fileop

import (
	"time"

	"github.com/alexe0110/most-app/internal/platform/convert"
)

// Limits of a PDF made from photos.
const (
	MaxPhotos      = 20
	MaxPhotosBytes = convert.MaxInputBytes // all photos together
)

// timeout bounds one engine operation; a pathological file must not hold a worker.
const timeout = 20 * time.Second

// Result is a file an operation made, with what is known about it.
type Result struct {
	Data          []byte
	Pages         int  // 0 when unknown or not a PDF
	Width, Height int  // 0 when unknown or not an image
	SignatureLost bool // a signature of a source PDF does not hold for Data
}

// imageResult describes data by its header; a format convert.ImageSize does not
// read keeps zero dimensions.
func imageResult(data []byte) Result {
	width, height, _ := convert.ImageSize(data)
	return Result{Data: data, Width: width, Height: height}
}
