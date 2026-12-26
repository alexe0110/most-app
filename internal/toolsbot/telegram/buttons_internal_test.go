package telegram

import (
	"slices"
	"testing"
	"unicode/utf8"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

func TestChoicesFor(t *testing.T) {
	images := toolsbot.Operations{toolsbot.OpPhotoPDF, toolsbot.OpCompress, toolsbot.OpWebPJPG}
	all := append(slices.Clone(images), toolsbot.OpPDFRotate, toolsbot.OpPDFPages, toolsbot.OpPDFMerge, toolsbot.OpFileInfo, toolsbot.OpFileClean)
	meta := toolsbot.Operations{toolsbot.OpFileInfo, toolsbot.OpFileClean}
	const webp, pdf = convert.FileWebP, convert.FilePDF
	tests := []struct {
		name  string
		files []source
		ops   toolsbot.Operations
		want  []string // the codes
	}{
		{"a small one", []source{{size: 2000}}, all, []string{"pdf", "size"}},
		{"too small to compress", []source{{size: 1 << 10}}, all, []string{"pdf"}},
		{"of an unknown size", []source{{}}, all, []string{"pdf", "size"}},
		{"exactly a target", []source{{size: 2 << 20}}, all, []string{"pdf", "size"}},
		{"over a target", []source{{size: 2<<20 + 1}}, all, []string{"pdf", "size"}},
		{"a large WebP", []source{{size: 6 << 20, typ: webp}}, images, []string{"pdf", "size", "jpg"}},
		{"several", []source{{size: 6 << 20, typ: webp}, {}}, all, []string{"pdf"}},
		{"compression only", []source{{typ: webp}}, toolsbot.Operations{toolsbot.OpCompress}, []string{"size"}},
		{"nothing fits", []source{{size: 1000}}, toolsbot.Operations{toolsbot.OpCompress, toolsbot.OpWebPJPG}, nil},
		{"everything is off", []source{{typ: webp}}, nil, nil},
		{"an image with everything on", []source{{size: 3 << 20, typ: webp}}, all, []string{"pdf", "size", "jpg", "info", "clean"}},
		{"a photo has no metadata", []source{{size: 1000}}, all, []string{"pdf"}},
		{"a PDF", []source{{kind: kindPDF, typ: pdf}}, all, []string{"rot", "keep", "drop", "info", "clean"}},
		{"a PDF of one page", []source{{kind: kindPDF, typ: pdf, pages: 1}}, all, []string{"rot", "info", "clean"}},
		{"a PDF of two pages", []source{{kind: kindPDF, typ: pdf, pages: 2}}, all, []string{"rot", "keep", "drop", "info", "clean"}},
		{"several PDFs", []source{{kind: kindPDF, typ: pdf}, {kind: kindPDF, typ: pdf}}, all, []string{"merge"}},
		{"a PDF with images only", []source{{kind: kindPDF, typ: pdf}}, images, nil},
		{"a PDF, merging only", []source{{kind: kindPDF, typ: pdf}}, toolsbot.Operations{toolsbot.OpPDFMerge}, nil},
		{"an Office file", []source{{kind: kindOther, typ: convert.FileDOCX}}, all, []string{"info", "clean"}},
		{"cleaning only", []source{{kind: kindOther, typ: convert.FileHEIC}}, meta[1:], []string{"clean"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var codes []string
			for _, c := range choicesFor(tt.files, tt.ops) {
				codes = append(codes, c.code)
				if a, ok := actionOf(c.code); ok {
					require.Equal(t, c.code, a.code(), "the code names the action")
				} else {
					require.Contains(t, []string{codeRotate, codeKeep, codeDrop, codeSize}, c.code, "it asks for more")
				}
			}
			require.Equal(t, tt.want, codes)

			// docs/texts.md: how wide a button may be, by the number in its row.
			d := draft{files: tt.files, token: tg.NewToken()}
			rows := menuKeyboard(d, tt.ops).InlineKeyboard
			for _, kb := range []*models.InlineKeyboardMarkup{
				rotateKeyboard(d.token), infoKeyboard(d.token, true), sizeKeyboard(d), formatKeyboard(d.token), backKeyboard(d.token),
			} {
				rows = append(rows, kb.InlineKeyboard...)
			}
			primary := 0
			for _, row := range menuKeyboard(d, tt.ops).InlineKeyboard {
				for _, b := range row {
					primary += len(b.Style) / len(stylePrimary)
				}
			}
			require.LessOrEqual(t, primary, 1, "one main action at most")
			for _, row := range rows {
				width := map[int]int{1: 25, 2: 15, 3: 10}[len(row)]
				for _, b := range row {
					require.LessOrEqual(t, utf8.RuneCountInString(b.Text), width, b.Text)
					require.LessOrEqual(t, len(b.CallbackData), 64, "the limit of Telegram")
					_, token, ok := parseButton(b.CallbackData)
					require.True(t, ok)
					require.Equal(t, d.token, token)
				}
			}
		})
	}
}

func TestActionOf_unknown(t *testing.T) {
	for _, code := range []string{"", "c", "c3", "c-1", "r", "r45", "rotate", "keep"} {
		_, ok := actionOf(code)
		require.False(t, ok, code)
	}
}

func TestResultKeyboard(t *testing.T) {
	token := tg.NewToken()
	tests := []struct {
		name, filesBot, token string
		want                  []string // the codes
	}{
		{"both", "most_files_bot", token, []string{codeAgain, codeKeepIt}},
		{"no draft", "most_files_bot", "", []string{codeKeepIt}},
		{"no other bot", "", token, []string{codeAgain}},
		{"neither", "", "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &handlers{Deps: Deps{FilesBot: tt.filesBot}}

			kb := h.resultKeyboard(tt.token)

			if tt.want == nil {
				require.Nil(t, kb)
				return
			}
			var codes []string
			for _, row := range kb.InlineKeyboard {
				require.Len(t, row, 1)
				b := row[0]
				require.LessOrEqual(t, utf8.RuneCountInString(b.Text), 25)
				require.Empty(t, b.IconCustomEmojiID, "nothing would replace a refused one")
				require.LessOrEqual(t, len(b.CallbackData), 64, "the limit of Telegram")
				code, _, ok := parseButton(b.CallbackData)
				require.True(t, ok)
				codes = append(codes, code)
			}
			require.Equal(t, tt.want, codes)
		})
	}
}
