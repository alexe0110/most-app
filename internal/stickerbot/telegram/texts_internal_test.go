package telegram

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// textLiterals are the string literals of texts.go by their line, imports apart.
func textLiterals(t *testing.T) map[string]string {
	t.Helper()
	files := token.NewFileSet()
	f, err := parser.ParseFile(files, "texts.go", nil, parser.SkipObjectResolution)
	require.NoError(t, err)
	out := map[string]string{}
	ast.Inspect(f, func(n ast.Node) bool {
		if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			text, err := strconv.Unquote(lit.Value)
			require.NoError(t, err)
			out[files.Position(lit.Pos()).String()] = text
		}
		return true
	})
	require.Greater(t, len(out), 200, "the texts are read")
	return out
}

// docs/texts.md, for every text at once.
func TestTexts(t *testing.T) {
	// The only numbers in words of their own: they are no limits.
	numbers := []string{"Название должно быть от 1 до %s. Пришли другое.", "Сделать за 1 купленную"}
	looseUnit := regexp.MustCompile(`(\d|%d) (МБ|⭐|%%|%s)`) // %s: a noun, see counted
	for at, text := range textLiterals(t) {
		lower := strings.ToLower(text)
		require.NotContains(t, lower, "набор", "%s: it is «пак»", at)
		require.NotContains(t, lower, "jpeg", "%s: it is JPG", at)
		require.NotContains(t, lower, "успешно", at)
		require.NotContains(t, text, "  ", at)
		require.NotContains(t, text, "%v", "%s: use a typed verb", at)
		require.NotRegexp(t, looseUnit, text, "%s: a number and its unit stay on one line", at)
		if !slices.Contains(numbers, text) {
			require.NotRegexp(t, `\d`, text, "%s: a number comes from its constant", at)
		}
	}
}

// A text with a limit names the constant that enforces it.
func TestTexts_limits(t *testing.T) {
	mb := fmt.Sprintf("%d\u00a0МБ", tg.MaxFileBytes>>20)
	mp := strconv.Itoa(convert.MaxPixels/1_000_000) + "\u00a0мегапиксел"
	failed := batchReport{res: stickerbot.BatchResult{Items: []stickerbot.BatchItem{
		{Outcome: stickerbot.BatchFailed, Err: stickerbot.ErrImageTooLarge}, {Outcome: stickerbot.BatchFailed, Err: stickerbot.ErrFileTooLarge},
	}}}.text()
	tests := []struct {
		name, text string
		want       []string
	}{
		{"a large file", explain(stickerbot.ErrFileTooLarge).text, []string{mb}},
		{"a large picture", explain(stickerbot.ErrImageTooLarge).text, []string{mp}},
		{"in an album", failed, []string{mb, mp}},
		{"an album's file", skipText(albumSkips{heavy: 1}), []string{mb}},
		{"an album's rest", skipText(albumSkips{extra: 1}), []string{
			strconv.Itoa(maxAlbumImages) + "\u00a0картин", fmt.Sprintf("%d\u00a0МБ", maxAlbumBytes>>20),
		}},
		{"a long text for a sticker", explain(stickerbot.ErrTextTooLong).text, []string{strconv.Itoa(stickerbot.MaxStickerText) + "\u00a0символ"}},
		{"no free mosaics", explain(stickerbot.ErrMosaicLimit).text, []string{fmt.Sprintf(" %d за %s", stickerbot.FreeMosaics, days(stickerbot.FreeWindow))}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, want := range tt.want {
				require.Contains(t, tt.text, want)
			}
			require.NotContains(t, tt.text, "%!")
		})
	}
}

// The longest captions fit Telegram's 1024 characters: a photo with a longer one
// is refused, and the mosaic is never seen.
func TestMosaicCaption_fits(t *testing.T) {
	most := stickerbot.MosaicPreview{Transparent: true, Grid: stickerbot.Grid{Cols: 10, Rows: 5}, CropLoss: 99, FreeLeft: 99, PaidLeft: 9999}
	offers := []stickerbot.Offer{{Units: 1}, {Units: 5}, stickerbot.ProOffer()}
	for _, takes := range []stickerbot.UseSource{"", stickerbot.UseFree, stickerbot.UsePaid, stickerbot.UsePro} {
		for _, s := range []mosaicScreen{{offers: offers}, {offers: offers[2:]}, {note: textBuyOpenCase}, {note: textBuyUnrecorded}} {
			s.MosaicPreview, s.changed = most, true
			s.Takes = takes

			text, _ := mosaicPreview("tok", s).screen(draft{photo: mosaicPhoto, takes: takes}, nil)

			require.LessOrEqual(t, len(utf16.Encode([]rune(text))), 1024, text)
			require.NotContains(t, text, "%!")
		}
	}
}
