package telegram

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/alexe0110/most-app/internal/platform/emoji"
	"github.com/alexe0110/most-app/internal/platform/fileop"
	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

// answers are the texts that depend on what the bot processes, if anything.
type answers struct {
	start, help, otherMedia, unknown string
}

func answersFor(ops toolsbot.Operations) answers {
	if len(ops) == 0 {
		return answers{start: textStart, help: textHelp, otherMedia: textOtherMedia, unknown: textUnknown}
	}
	what := wanted(ops)
	return answers{
		start: fmt.Sprintf(textStartOn, invited(ops), startLines(ops)), help: helpText(ops),
		otherMedia: fmt.Sprintf(textOtherMediaOn, what), unknown: fmt.Sprintf(textUnknownOn, what),
	}
}

// invited is what the greeting asks for, after «пришли»; the exact types are in /help.
func invited(ops toolsbot.Operations) string {
	images, pdfs, metadata := convertsImages(ops), takes(ops, kindPDF), readsMetadata(ops)
	switch {
	case images && (pdfs || metadata):
		return partSendAny
	case images:
		return partWantImages
	case metadata:
		return partSendFile
	}
	return partSendPDF
}

// startLines names the allowed operations in short, a line for each kind of them.
func startLines(ops toolsbot.Operations) string {
	var lines []string
	add := func(line string) { lines = append(lines, "• "+line) }
	if images := startImages(ops); len(images) > 0 {
		add(listed(images, partAnd))
	}
	switch pages, merge := ops.Has(toolsbot.OpPDFRotate) || ops.Has(toolsbot.OpPDFPages), ops.Has(toolsbot.OpPDFMerge); {
	case pages && merge:
		add(partStartPagesMerge)
	case pages:
		add(partStartPages)
	case merge:
		add(partStartMerge)
	}
	switch info, clean := ops.Has(toolsbot.OpFileInfo), ops.Has(toolsbot.OpFileClean); {
	case info && clean:
		add(partStartMetadata)
	case info:
		add(partStartInfo)
	case clean:
		add(partStartClean)
	}
	return strings.Join(lines, "\n")
}

// startImages are the items of the line about photos; the first one names them.
func startImages(ops toolsbot.Operations) []string {
	var items []string
	for _, i := range []struct {
		op         toolsbot.Operation
		first, too string
	}{
		{toolsbot.OpPhotoPDF, partStartToPDF, ""},
		{toolsbot.OpCompress, partStartCompress, partStartCompressToo},
		{toolsbot.OpWebPJPG, partStartToJPG, partStartToJPG},
	} {
		switch {
		case !ops.Has(i.op):
		case len(items) == 0:
			items = append(items, i.first)
		default:
			items = append(items, i.too)
		}
	}
	return items
}

// wanted is what the user is invited to send, after «пришли».
func wanted(ops toolsbot.Operations) string {
	images := convertsImages(ops)
	switch {
	case readsMetadata(ops) && images:
		return partWantAll
	case readsMetadata(ops):
		return partWantFiles
	case images && takes(ops, kindPDF):
		return partWantImagesPDF
	case images:
		return partWantImages
	}
	return partWantPDF
}

// takenTypes lists the types of files the bot takes: «JPG, PNG, WEBP и PDF».
func takenTypes(ops toolsbot.Operations) string {
	images := []string{nameTypeJPG, nameTypePNG, nameTypeWebP}
	switch {
	case readsMetadata(ops):
		return listed(append(images, nameTypeHEIC, nameTypePDF, nameTypeDOCX, nameTypeXLSX, nameTypePPTX), partAnd)
	case !convertsImages(ops):
		return nameTypePDF
	case takes(ops, kindPDF):
		return listed(append(images, nameTypePDF), partAnd)
	}
	return listed(images, partAnd)
}

// listed joins the items, at least one: «a, b и c».
func listed(items []string, last string) string {
	n := len(items) - 1
	if n == 0 {
		return items[0]
	}
	return fmt.Sprintf(last, strings.Join(items[:n], ", "), items[n])
}

// helpText names the allowed operations and nothing else.
func helpText(ops toolsbot.Operations) string {
	limits := fmt.Sprintf(textHelpTypes, takenTypes(ops), megabytes(tg.MaxFileBytes))
	if takes(ops, kindImage) {
		limits += " " + textHelpPhoto
	}
	return fmt.Sprintf(textHelpOn, emoji.Help.Tag(), sendingHelp(ops), helpLines(ops), limits)
}

// sendingHelp says what to send and, if files can be joined, how to send several.
func sendingHelp(ops toolsbot.Operations) string {
	text := fmt.Sprintf(textHelpSend, wanted(ops))
	switch photos, pdfs := together(ops, kindImage), together(ops, kindPDF); {
	case photos && pdfs:
		return text + " " + fmt.Sprintf(textHelpMany, partManyBoth)
	case photos:
		return text + " " + fmt.Sprintf(textHelpMany, partManyPhotos)
	case pdfs:
		return text + " " + fmt.Sprintf(textHelpMany, partManyPDFs)
	}
	return text
}

func helpLines(ops toolsbot.Operations) string {
	lines := make([]string, len(ops))
	for i, op := range ops {
		lines[i] = helpLine(op)
	}
	return strings.Join(lines, "\n")
}

func helpLine(op toolsbot.Operation) string {
	switch op {
	case toolsbot.OpPhotoPDF:
		return fmt.Sprintf(textHelpPDF, pageLimit(maxDraftFiles))
	case toolsbot.OpCompress:
		return fmt.Sprintf(textHelpCompress, targetList())
	case toolsbot.OpWebPJPG:
		return textHelpJPG
	case toolsbot.OpPDFRotate:
		return textHelpRotate
	case toolsbot.OpPDFPages:
		return textHelpPages
	case toolsbot.OpPDFMerge:
		return fmt.Sprintf(textHelpMerge, fileLimit(), megabytes(fileop.MaxPhotosBytes))
	case toolsbot.OpFileInfo:
		return textHelpInfo
	}
	return textHelpClean
}

// targetList is the sizes to compress to: «1, 2 или 5 МБ».
func targetList() string {
	var sizes []string
	for _, mb := range compressTargets() {
		sizes = append(sizes, strconv.Itoa(mb))
	}
	sizes[len(sizes)-1] = megabytes(compressTargets()[len(sizes)-1] << 20)
	return listed(sizes, partOr)
}
