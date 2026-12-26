package toolsbot

import "context"

// Files downloads what the user has sent.
type Files interface {
	// Download fetches the files in order and keeps them under one limit of total
	// bytes. It stops at the first failure and returns the files fetched before it:
	// ErrFileTooLarge over the limit, ErrDownload for anything else. ctx must hold
	// a media slot.
	Download(ctx context.Context, fileIDs []string) ([][]byte, error)
}

// File is a file an operation made.
type File struct {
	Data  []byte
	Pages int // 0 when it is not a PDF
}

// Converter makes the files. It is CPU-heavy, bounds the time of each call and
// runs under the media slot in ctx. An image it cannot read is ErrUnsupported or
// ErrImageTooLarge.
type Converter interface {
	// PhotosToPDF puts each image on its own page, in order.
	PhotosToPDF(ctx context.Context, images [][]byte) (File, error)
	// Compress makes a JPG that fits maxBytes, or the smallest one it can;
	// ErrNoGain if that is not smaller than the image, or the image fits already.
	Compress(ctx context.Context, image []byte, maxBytes int) (File, error)
	// ToJPG converts an image to JPG.
	ToJPG(ctx context.Context, image []byte) (File, error)
}
