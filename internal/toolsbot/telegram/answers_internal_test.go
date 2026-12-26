package telegram

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

// TOOLS_OPERATIONS may allow any of the operations: the texts name no other one, and
// every button does an allowed one.
func TestAnswers_everySubset(t *testing.T) {
	all := slices.Concat(imageOps(), pdfOps(), metadataOps())
	// Words of the greeting and of /help that promise an operation.
	promises := []struct {
		word string
		ops  toolsbot.Operations
	}{
		{"сжати", toolsbot.Operations{toolsbot.OpCompress}},
		{"сжать", toolsbot.Operations{toolsbot.OpCompress}},
		{"формата фото", toolsbot.Operations{toolsbot.OpWebPJPG}},
		{"смена формата", toolsbot.Operations{toolsbot.OpWebPJPG}},
		{"фото в pdf", toolsbot.Operations{toolsbot.OpPhotoPDF}},
		{"склейка", toolsbot.Operations{toolsbot.OpPDFMerge}},
		{"склеить", toolsbot.Operations{toolsbot.OpPDFMerge}},
		{"страницы pdf", toolsbot.Operations{toolsbot.OpPDFRotate, toolsbot.OpPDFPages}},
		{"повернуть", toolsbot.Operations{toolsbot.OpPDFRotate}},
		{"соберу в один pdf", toolsbot.Operations{toolsbot.OpPhotoPDF, toolsbot.OpPDFMerge}},
		{"метаданн", toolsbot.Operations{toolsbot.OpFileInfo, toolsbot.OpFileClean}},
	}
	files := [][]source{
		{{size: 3 << 20}}, {{size: 3 << 20, typ: convert.FilePNG}}, {{size: 500, typ: convert.FileWebP}},
		{{kind: kindPDF, typ: convert.FilePDF}}, {{kind: kindPDF, typ: convert.FilePDF, pages: 1}},
		{{kind: kindPDF, typ: convert.FilePDF}, {kind: kindPDF, typ: convert.FilePDF}},
		{{}, {}}, {{kind: kindOther, typ: convert.FileDOCX}},
	}
	needs := map[string]toolsbot.Operation{
		codePDF: toolsbot.OpPhotoPDF, codeSize: toolsbot.OpCompress, codeJPG: toolsbot.OpWebPJPG,
		codeRotate: toolsbot.OpPDFRotate, codeKeep: toolsbot.OpPDFPages, codeDrop: toolsbot.OpPDFPages,
		codeMerge: toolsbot.OpPDFMerge, codeInfo: toolsbot.OpFileInfo, codeClean: toolsbot.OpFileClean,
	}
	for mask := 1; mask < 1<<len(all); mask++ {
		var ops toolsbot.Operations
		for i, op := range all {
			if mask&(1<<i) != 0 {
				ops = append(ops, op)
			}
		}

		texts := answersFor(ops)
		task := strings.Join([]string{invited(ops), startLines(ops)}, "\n\n")

		for _, text := range []string{texts.start, texts.help, texts.otherMedia, texts.unknown, task} {
			require.NotContains(t, text, "%!", "%v", ops)
			require.NotContains(t, text, "• \n", "%v", ops)
			require.False(t, strings.HasSuffix(text, "• "), "%v", ops)
			require.LessOrEqual(t, len(utf16.Encode([]rune(text))), 4096, "%v", ops)
			lower := strings.ToLower(text)
			for _, p := range promises {
				if !hasAny(ops, p.ops) {
					require.NotContains(t, lower, p.word, "%v: %s", ops, text)
				}
			}
		}
		require.NotEmpty(t, startLines(ops), "%v", ops)
		for _, f := range files {
			for _, c := range choicesFor(f, ops) {
				require.True(t, ops.Has(needs[c.code]), "%v: a button %q", ops, c.code)
			}
		}
	}
}
