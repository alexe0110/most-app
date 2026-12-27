package toolsbot

import (
	"fmt"
	"slices"
	"strings"
)

// Operation is something the bot does with files. The names are the allowlist of
// the configuration and the log, so they never change their meaning.
type Operation string

// The operations the bot knows; which of them are on is up to Operations.
const (
	OpPhotoPDF Operation = "photo_pdf" // one or several images to a PDF
	OpCompress Operation = "compress"  // an image to a JPG or a PNG of a chosen size
	OpWebPJPG  Operation = "webp_jpg"  // a WebP image to a JPG

	OpPDFRotate Operation = "pdf_rotate" // every page of a PDF turned
	OpPDFPages  Operation = "pdf_pages"  // chosen pages of a PDF kept or removed
	OpPDFMerge  Operation = "pdf_merge"  // several PDFs to one

	OpFileInfo  Operation = "file_info"  // what metadata a file carries; makes no file
	OpFileClean Operation = "file_clean" // a copy without the metadata the bot knows
)

// Operations are the allowed operations, each once; empty: everything is off.
type Operations []Operation

// allOperations is every known operation, in the order the user reads them.
func allOperations() Operations {
	return Operations{OpPhotoPDF, OpCompress, OpWebPJPG, OpPDFRotate, OpPDFPages, OpPDFMerge, OpFileInfo, OpFileClean}
}

// files is how many files the operation takes: at least and at most, 0 for no limit
// of its own.
func (op Operation) files() (least, most int) {
	switch op {
	case OpPhotoPDF:
		return 1, 0
	case OpPDFMerge:
		return 2, 0
	}
	return 1, 1
}

// ParseOperations reads a comma-separated allowlist. A blank one is empty; an
// unknown, empty or repeated name is an error, so that a typo does not silently
// leave an operation off.
func ParseOperations(raw string) (Operations, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var listed Operations
	for name := range strings.SplitSeq(raw, ",") {
		op := Operation(strings.TrimSpace(name))
		switch {
		case !allOperations().Has(op):
			return nil, fmt.Errorf("unknown operation %q: want some of %v", op, allOperations())
		case listed.Has(op):
			return nil, fmt.Errorf("operation %q is listed twice", op)
		}
		listed = append(listed, op)
	}
	return slices.DeleteFunc(allOperations(), func(op Operation) bool { return !listed.Has(op) }), nil
}

// Has reports whether op is allowed.
func (o Operations) Has(op Operation) bool { return slices.Contains(o, op) }
