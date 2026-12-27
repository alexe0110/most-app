package toolsbot

import (
	"context"

	"github.com/alexe0110/most-app/internal/platform/convert"
)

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
	Pages int // 0 when it is not a PDF or the count is unknown
	// SignatureLost: a source PDF has an electronic signature or a timestamp, which does
	// not hold for this file.
	SignatureLost bool
}

// Found is what a file carries, by its content and not by its name.
type Found struct {
	convert.FileInfo
	Refusal error // why Clean would turn the file down; nil when it would not
}

// Cleaned is a copy without the metadata the bot knows. It passed the check: After is
// what was read in it, Before is what the user's file has.
type Cleaned struct {
	File
	Before, After convert.FileInfo
}

// Converter makes the files. It is CPU-heavy, bounds the time of each call and
// runs under the media slot in ctx. Its errors are those of this package and never
// quote the file: they are logged.
type Converter interface {
	Images
	PDFs
	Metadata
}

// Images works on pictures. One it cannot read is ErrUnsupported or ErrImageTooLarge.
type Images interface {
	// PhotosToPDF puts each image on its own page, in order.
	PhotosToPDF(ctx context.Context, images [][]byte) (File, error)
	// Compress makes an image of the format that fits maxBytes, or the smallest one it
	// can; ErrNoGain if that is not smaller than the source, or the source fits already.
	Compress(ctx context.Context, image []byte, maxBytes int, format convert.Format) (File, error)
	// ToJPG converts an image to JPG.
	ToJPG(ctx context.Context, image []byte) (File, error)
}

// PDFs works on PDFs. One it cannot read is ErrUnreadable or ErrTooManyPages.
type PDFs interface {
	// PageCount is the number of pages.
	PageCount(ctx context.Context, pdf []byte) (int, error)
	// Rotate turns every page clockwise by 90, 180 or 270 degrees.
	Rotate(ctx context.Context, pdf []byte, degrees int) (File, error)
	// SelectPages leaves the chosen pages or the others, in the order of the file.
	SelectPages(ctx context.Context, pdf []byte, pages PageSelection) (File, error)
	// Merge joins the PDFs in order; ErrRestricted if one of them forbids changes.
	Merge(ctx context.Context, pdfs [][]byte) (File, error)
}

// Metadata reads and removes metadata. A file it cannot read is ErrUnsupported,
// ErrUnreadable or ErrTooManyPages.
type Metadata interface {
	// Inspect reads the metadata; a PDF behind a password is no error.
	Inspect(ctx context.Context, data []byte) (Found, error)
	// Clean makes a copy without the metadata Inspect knows and checks it. A file
	// with a Refusal is refused with it.
	Clean(ctx context.Context, data []byte) (Cleaned, error)
}
