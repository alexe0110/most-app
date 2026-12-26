package telegram

import (
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

func TestActionsFor(t *testing.T) {
	all := toolsbot.Operations{toolsbot.OpPhotoPDF, toolsbot.OpCompress, toolsbot.OpWebPJPG}
	tests := []struct {
		name   string
		images []image
		ops    toolsbot.Operations
		want   []string // the codes
	}{
		{"a small one", []image{{size: 1000}}, all, []string{"pdf"}},
		{"of an unknown size", []image{{}}, all, []string{"pdf", "c1", "c2", "c5"}},
		{"exactly a target", []image{{size: 2 << 20}}, all, []string{"pdf", "c1"}},
		{"over a target", []image{{size: 2<<20 + 1}}, all, []string{"pdf", "c1", "c2"}},
		{"a large WebP", []image{{size: 6 << 20, webp: true}}, all, []string{"pdf", "jpg", "c1", "c2", "c5"}},
		{"several", []image{{size: 6 << 20, webp: true}, {}}, all, []string{"pdf"}},
		{"compression only", []image{{webp: true}}, toolsbot.Operations{toolsbot.OpCompress}, []string{"c1", "c2", "c5"}},
		{"nothing fits", []image{{size: 1000}}, toolsbot.Operations{toolsbot.OpCompress, toolsbot.OpWebPJPG}, nil},
		{"everything is off", []image{{webp: true}}, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var codes []string
			for _, a := range actionsFor(tt.images, tt.ops) {
				codes = append(codes, a.code())
				back, ok := actionOf(a.code())
				require.True(t, ok)
				require.Equal(t, a, back, "the code names the action")
			}
			require.Equal(t, tt.want, codes)

			// docs/texts.md: how wide a button may be, by the number in its row.
			d := draft{images: tt.images, token: tg.NewToken()}
			for _, row := range menuKeyboard(d, tt.ops).InlineKeyboard {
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
	for _, code := range []string{"", "c", "c3", "c-1", "rotate"} {
		_, ok := actionOf(code)
		require.False(t, ok, code)
	}
}
