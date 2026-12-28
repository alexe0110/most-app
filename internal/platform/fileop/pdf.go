package fileop

import (
	"context"

	"github.com/alexe0110/most-app/internal/platform/convert"
)

// Rotate turns every page clockwise by degrees (90, 180 or 270).
func Rotate(ctx context.Context, pdf []byte, degrees int) (Result, error) {
	return editPDF(ctx, func(ctx context.Context) (convert.EditedPDF, error) {
		return convert.RotatePDF(ctx, pdf, degrees)
	})
}

// SelectPages keeps (keep) or removes the pages of sel ("1-3,5"). A selection
// that does not fit the document or leaves no page is convert.ErrBadPageRange.
func SelectPages(ctx context.Context, pdf []byte, sel string, keep bool) (Result, error) {
	return editPDF(ctx, func(ctx context.Context) (convert.EditedPDF, error) {
		return convert.SelectPages(ctx, pdf, sel, keep)
	})
}

// Merge joins the PDFs in order into one. One that forbids changes is
// convert.ErrPDFRestricted.
func Merge(ctx context.Context, pdfs [][]byte) (Result, error) {
	return editPDF(ctx, func(ctx context.Context) (convert.EditedPDF, error) {
		return convert.MergePDF(ctx, pdfs)
	})
}

// PageCount validates a PDF and returns its number of pages.
func PageCount(ctx context.Context, pdf []byte) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return convert.PageCount(ctx, pdf)
}

// editPDF runs an operation that makes a PDF and counts the pages of the result,
// each under its own timeout.
func editPDF(ctx context.Context, edit func(ctx context.Context) (convert.EditedPDF, error)) (Result, error) {
	ectx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	made, err := edit(ectx)
	if err != nil {
		return Result{}, err
	}
	res := Result{Data: made.Data, SignatureLost: made.SignatureLost}
	// The file is made: a failed count only leaves the page count unknown.
	if n, err := PageCount(ctx, made.Data); err == nil {
		res.Pages = n
	}
	return res, nil
}
