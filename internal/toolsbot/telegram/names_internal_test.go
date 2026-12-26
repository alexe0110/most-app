package telegram

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/toolsbot"
)

func TestResultName(t *testing.T) {
	now := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		op   toolsbot.Operation
		file []string // the names of the user's files
		want string
	}{
		{"compressed", toolsbot.OpCompress, []string{"Паспорт.png"}, "Паспорт-сжатый.jpg"},
		{"to JPG", toolsbot.OpWebPJPG, []string{"cat.WEBP"}, "cat-JPG.jpg"},
		{"one file to PDF", toolsbot.OpPhotoPDF, []string{"Договор.jpg"}, "Договор-PDF.pdf"},
		{"a photo to PDF", toolsbot.OpPhotoPDF, []string{""}, "Скан 10.11.2026.pdf"},
		{"several files to PDF", toolsbot.OpPhotoPDF, []string{"Договор.jpg", "Паспорт.jpg"}, "Скан 10.11.2026.pdf"},
		{"a photo", toolsbot.OpCompress, []string{""}, "фото-сжатый.jpg"},
		{"a tail that is no extension", toolsbot.OpCompress, []string{"Чек 12.05"}, "Чек 12.05-сжатый.jpg"},
		{"an extension only", toolsbot.OpCompress, []string{".jpg"}, "фото-сжатый.jpg"},
		{"path separators", toolsbot.OpCompress, []string{`../a\b/c.jpg`}, ".._a_b_c-сжатый.jpg"},
		{"control and bidi characters", toolsbot.OpCompress, []string{"a\u202egpj\x00\nb.jpg"}, "agpj b-сжатый.jpg"},
		{"HTML is just text", toolsbot.OpCompress, []string{`<b>&"x".jpg`}, `<b>&"x"-сжатый.jpg`},
		{"control characters only", toolsbot.OpCompress, []string{"\x00\u200b\u202e"}, "фото-сжатый.jpg"},
		{"an empty name", toolsbot.OpPhotoPDF, []string{""}, "Скан 10.11.2026.pdf"},
		{"broken UTF-8", toolsbot.OpCompress, []string{"a\xffb.jpg"}, "ab-сжатый.jpg"},
		{"too long", toolsbot.OpCompress, []string{strings.Repeat("я", 300) + ".jpg"}, strings.Repeat("я", maxNameRunes) + "-сжатый.jpg"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			images := make([]image, len(tt.file))
			for i, name := range tt.file {
				images[i].name = baseName(name)
			}
			require.Equal(t, tt.want, resultName(images, tt.op, now))
		})
	}
}
