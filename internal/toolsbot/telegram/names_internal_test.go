package telegram

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

func TestResultName(t *testing.T) {
	const compressPNG = toolsbot.OpCompress + " to PNG" // of the test alone: the format is not a part of the operation
	now := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		op   toolsbot.Operation
		file []string // the names of the user's files
		want string
		kind kind
		typ  convert.FileType
	}{
		{"compressed", toolsbot.OpCompress, []string{"Паспорт.png"}, "Паспорт-сжатый.jpg", kindImage, ""},
		{"compressed in PNG", compressPNG, []string{"Паспорт.png"}, "Паспорт-сжатый.png", kindImage, ""},
		{"to JPG", toolsbot.OpWebPJPG, []string{"cat.WEBP"}, "cat-JPG.jpg", kindImage, ""},
		{"one file to PDF", toolsbot.OpPhotoPDF, []string{"Договор.jpg"}, "Договор-PDF.pdf", kindImage, ""},
		{"a photo to PDF", toolsbot.OpPhotoPDF, []string{""}, "Скан 10.11.2026.pdf", kindImage, ""},
		{"several files to PDF", toolsbot.OpPhotoPDF, []string{"Договор.jpg", "Паспорт.jpg"}, "Скан 10.11.2026.pdf", kindImage, ""},
		{"a photo", toolsbot.OpCompress, []string{""}, "фото-сжатый.jpg", kindImage, ""},
		{"a tail that is no extension", toolsbot.OpCompress, []string{"Чек 12.05"}, "Чек 12.05-сжатый.jpg", kindImage, ""},
		{"an extension only", toolsbot.OpCompress, []string{".jpg"}, "фото-сжатый.jpg", kindImage, ""},
		{"path separators", toolsbot.OpCompress, []string{`../a\b/c.jpg`}, ".._a_b_c-сжатый.jpg", kindImage, ""},
		{"control and bidi characters", toolsbot.OpCompress, []string{"a\u202egpj\x00\nb.jpg"}, "agpj b-сжатый.jpg", kindImage, ""},
		{"HTML is just text", toolsbot.OpCompress, []string{`<b>&"x".jpg`}, `<b>&"x"-сжатый.jpg`, kindImage, ""},
		{"control characters only", toolsbot.OpCompress, []string{"\x00\u200b\u202e"}, "фото-сжатый.jpg", kindImage, ""},
		{"an empty name", toolsbot.OpPhotoPDF, []string{""}, "Скан 10.11.2026.pdf", kindImage, ""},
		{"broken UTF-8", toolsbot.OpCompress, []string{"a\xffb.jpg"}, "ab-сжатый.jpg", kindImage, ""},
		{"too long", toolsbot.OpCompress, []string{strings.Repeat("я", 300) + ".jpg"}, strings.Repeat("я", maxNameRunes) + "-сжатый.jpg", kindImage, ""},
		{"rotated", toolsbot.OpPDFRotate, []string{"Договор.PDF"}, "Договор-изменён.pdf", kindPDF, ""},
		{"pages of a PDF without a name", toolsbot.OpPDFPages, []string{""}, "файл-изменён.pdf", kindPDF, ""},
		{"merged: named after the first", toolsbot.OpPDFMerge, []string{"a.pdf", "b.pdf"}, "a-изменён.pdf", kindPDF, ""},
		{"cleaned", toolsbot.OpFileClean, []string{"Отчёт.docx"}, "Отчёт-очищен.docx", kindOther, convert.FileDOCX},
		{"cleaned: the type of the content", toolsbot.OpFileClean, []string{"IMG_1.png"}, "IMG_1-очищен.jpg", kindImage, convert.FileJPEG},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			from := make([]source, len(tt.file))
			for i, name := range tt.file {
				from[i] = source{name: baseName(name), kind: tt.kind}
			}
			a := action{op: tt.op, format: convert.JPEG}
			if tt.op == compressPNG {
				a = action{op: toolsbot.OpCompress, format: convert.PNG}
			}
			require.Equal(t, tt.want, resultName(from, a, tt.typ, now))
		})
	}
}
