package engine

import (
	"context"
	"fmt"

	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/fileop"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

// Converter implements toolsbot.Converter.
type Converter struct{}

var _ toolsbot.Converter = Converter{}

// PhotosToPDF puts each image on its own page.
func (Converter) PhotosToPDF(ctx context.Context, images [][]byte) (toolsbot.File, error) {
	res, err := fileop.PhotosToPDF(ctx, images)
	return file("photos to pdf", res, err)
}

// Compress makes an image of at most maxBytes, if it can.
func (Converter) Compress(ctx context.Context, image []byte, maxBytes int, format convert.Format) (toolsbot.File, error) {
	res, err := fileop.Compress(ctx, image, maxBytes, format)
	return file("compress", res, err)
}

// ToJPG converts an image to JPG.
func (Converter) ToJPG(ctx context.Context, image []byte) (toolsbot.File, error) {
	res, err := fileop.ToJPG(ctx, image)
	return file("to jpg", res, err)
}

// PageCount counts the pages of a PDF.
func (Converter) PageCount(ctx context.Context, pdf []byte) (int, error) {
	n, err := fileop.PageCount(ctx, pdf)
	if err != nil {
		return 0, fmt.Errorf("count pages: %w", domainErr(err))
	}
	return n, nil
}

// Rotate turns every page of a PDF.
func (Converter) Rotate(ctx context.Context, pdf []byte, degrees int) (toolsbot.File, error) {
	res, err := fileop.Rotate(ctx, pdf, degrees)
	return file("rotate", res, err)
}

// SelectPages leaves the chosen pages of a PDF, or the others.
func (Converter) SelectPages(ctx context.Context, pdf []byte, pages toolsbot.PageSelection) (toolsbot.File, error) {
	res, err := fileop.SelectPages(ctx, pdf, pages.Range, pages.Keep)
	return file("select pages", res, err)
}

// Merge joins PDFs into one.
func (Converter) Merge(ctx context.Context, pdfs [][]byte) (toolsbot.File, error) {
	res, err := fileop.Merge(ctx, pdfs)
	return file("merge", res, err)
}

// Inspect reads the metadata of a file.
func (Converter) Inspect(ctx context.Context, data []byte) (toolsbot.Found, error) {
	info, err := fileop.Inspect(ctx, data)
	if err != nil {
		return toolsbot.Found{}, fmt.Errorf("inspect: %w", domainErr(err))
	}
	found := toolsbot.Found{FileInfo: info}
	if refusal := fileop.CleanRefusal(info); refusal != nil {
		found.Refusal = domainErr(refusal)
	}
	return found, nil
}

// Clean makes a checked copy of a file without its metadata.
func (Converter) Clean(ctx context.Context, data []byte) (toolsbot.Cleaned, error) {
	before, err := fileop.Inspect(ctx, data)
	if err != nil {
		return toolsbot.Cleaned{}, fmt.Errorf("inspect: %w", domainErr(err))
	}
	res, after, err := fileop.Clean(ctx, data, before)
	made, err := file("clean", res, err)
	if err != nil {
		return toolsbot.Cleaned{}, err
	}
	return toolsbot.Cleaned{File: made, Before: before, After: after}, nil
}

// file is the domain's view of what an operation of fileop returned.
func file(op string, res fileop.Result, err error) (toolsbot.File, error) {
	if err != nil {
		return toolsbot.File{}, fmt.Errorf("%s: %w", op, domainErr(err))
	}
	return toolsbot.File{Data: res.Data, Pages: res.Pages, SignatureLost: res.SignatureLost}, nil
}
