package telegram

import (
	"slices"

	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/fileop"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

// What the allowed operations can do with which files.

// maxDraftFiles is how many files one draft holds: the pages of a PDF made from photos,
// or PDFs to merge. Each is a download of its own within the time of one operation.
const maxDraftFiles = fileop.MaxPhotos

// The operations by what they are about.
func imageOps() toolsbot.Operations {
	return toolsbot.Operations{toolsbot.OpPhotoPDF, toolsbot.OpCompress, toolsbot.OpWebPJPG}
}

func pdfOps() toolsbot.Operations {
	return toolsbot.Operations{toolsbot.OpPDFRotate, toolsbot.OpPDFPages, toolsbot.OpPDFMerge}
}

func metadataOps() toolsbot.Operations {
	return toolsbot.Operations{toolsbot.OpFileInfo, toolsbot.OpFileClean}
}

func hasAny(ops, some toolsbot.Operations) bool { return slices.ContainsFunc(some, ops.Has) }

func convertsImages(ops toolsbot.Operations) bool { return hasAny(ops, imageOps()) }

func readsMetadata(ops toolsbot.Operations) bool { return hasAny(ops, metadataOps()) }

// takes reports whether there is an operation for files of the kind.
func takes(ops toolsbot.Operations, k kind) bool {
	switch k {
	case kindImage:
		return convertsImages(ops) || readsMetadata(ops)
	case kindPDF:
		return hasAny(ops, pdfOps()) || readsMetadata(ops)
	}
	return readsMetadata(ops)
}

// together reports whether several files of the kind can be worked on at once: to be
// joined into one PDF.
func together(ops toolsbot.Operations, k kind) bool {
	switch k {
	case kindImage:
		return ops.Has(toolsbot.OpPhotoPDF)
	case kindPDF:
		return ops.Has(toolsbot.OpPDFMerge)
	}
	return false
}

// choice is a button of a draft.
type choice struct{ label, code string }

// choicesFor lists what can be done with the files of a draft: only allowed
// operations and only those that suit the files.
func choicesFor(files []source, ops toolsbot.Operations) []choice {
	first, many := files[0], len(files) > 1
	var out []choice
	offer := func(op toolsbot.Operation, label, code string) {
		if ops.Has(op) {
			out = append(out, choice{label, code})
		}
	}
	switch {
	case many && first.kind == kindPDF:
		offer(toolsbot.OpPDFMerge, btnMerge, codeMerge)
		return out
	case many:
		offer(toolsbot.OpPhotoPDF, btnBuildPDF, codePDF)
		return out
	case first.kind == kindPDF:
		offer(toolsbot.OpPDFRotate, btnRotate, codeRotate)
		if first.pages != 1 { // there would be nothing to choose from
			offer(toolsbot.OpPDFPages, btnKeep, codeKeep)
			offer(toolsbot.OpPDFPages, btnDrop, codeDrop)
		}
	case first.kind == kindImage:
		out = imageChoices(first, ops)
	}
	if first.typ != "" {
		offer(toolsbot.OpFileInfo, btnInfo, codeInfo)
		offer(toolsbot.OpFileClean, btnClean, codeClean)
	}
	return out
}

// imageChoices are the conversions that can change the image.
func imageChoices(img source, ops toolsbot.Operations) []choice {
	var out []choice
	if ops.Has(toolsbot.OpPhotoPDF) {
		out = append(out, choice{btnPDF, codePDF})
	}
	if ops.Has(toolsbot.OpCompress) && !img.fits(minCompressKB<<10) {
		out = append(out, choice{btnCompress, codeSize})
	}
	if img.typ == convert.FileWebP && ops.Has(toolsbot.OpWebPJPG) {
		out = append(out, choice{btnJPG, codeJPG})
	}
	return out
}

// sizesFor are the sizes in megabytes that can change the image.
func sizesFor(img source) []int {
	return slices.DeleteFunc(compressTargets(), func(mb int) bool { return img.fits(mb << 20) })
}

// fits reports whether the file is known to be within limit bytes already.
func (s source) fits(limit int) bool { return s.size > 0 && s.size <= int64(limit) }
