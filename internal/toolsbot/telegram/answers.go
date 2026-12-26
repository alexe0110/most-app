package telegram

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/alexe0110/most-app/internal/platform/fileop"
	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

// answers are the texts that depend on whether the bot processes files at all.
type answers struct {
	start, help, otherMedia, unknown string
}

func answersFor(ops toolsbot.Operations) answers {
	if len(ops) == 0 {
		return answers{start: textStart, help: textHelp, otherMedia: textOtherMedia, unknown: textUnknown}
	}
	return answers{start: textStartOn, help: helpText(ops), otherMedia: textOtherMediaOn, unknown: textUnknownOn}
}

// helpText names the allowed operations and nothing else.
func helpText(ops toolsbot.Operations) string {
	lines := make([]string, len(ops))
	for i, op := range ops {
		switch op {
		case toolsbot.OpPhotoPDF:
			lines[i] = fmt.Sprintf(textHelpPDF, pageLimit(fileop.MaxPhotos))
		case toolsbot.OpCompress:
			lines[i] = fmt.Sprintf(textHelpCompress, targetList())
		case toolsbot.OpWebPJPG:
			lines[i] = textHelpJPG
		}
	}
	return fmt.Sprintf(textHelpOn, strings.Join(lines, "\n"), megabytes(tg.MaxFileBytes))
}

// targetList is the sizes to compress to: «1, 2 или 5 МБ».
func targetList() string {
	sizes := compressTargets()
	first := make([]string, len(sizes)-1)
	for i := range first {
		first[i] = strconv.Itoa(sizes[i])
	}
	return fmt.Sprintf(partOr, strings.Join(first, ", "), megabytes(sizes[len(sizes)-1]<<20))
}
