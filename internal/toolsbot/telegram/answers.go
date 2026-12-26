package telegram

import (
	"fmt"
	"strconv"
	"strings"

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
		start: fmt.Sprintf(textStartOn, what), help: helpText(ops),
		otherMedia: fmt.Sprintf(textOtherMediaOn, what), unknown: fmt.Sprintf(textUnknownOn, what),
	}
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

// listed joins two items or more: «a, b и c».
func listed(items []string, last string) string {
	n := len(items) - 1
	return fmt.Sprintf(last, strings.Join(items[:n], ", "), items[n])
}

// helpText names the allowed operations and nothing else.
func helpText(ops toolsbot.Operations) string {
	limits := fmt.Sprintf(textHelpTypes, takenTypes(ops), megabytes(tg.MaxFileBytes))
	if takes(ops, kindImage) {
		limits += " " + textHelpPhoto
	}
	return fmt.Sprintf(textHelpOn, wanted(ops), helpLines(ops), limits)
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
		return fmt.Sprintf(textHelpMerge, fileLimit(maxDraftFiles), megabytes(fileop.MaxPhotosBytes))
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
