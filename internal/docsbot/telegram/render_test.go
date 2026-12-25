package telegram

import (
	"html"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
)

func TestTruncateMiddle_zwjAndCombining(t *testing.T) {
	family := "👨‍👩‍👧" // one glyph, five runes
	tests := []struct {
		name string
		in   string
		n    int
	}{
		{"zwj family", strings.Repeat(family, 6), 12},
		{"flags", strings.Repeat("🇰🇿", 10), 7},
		{"combining accent", strings.Repeat("е́", 20), 9},
		{"huge", strings.Repeat("я", 100000), 30},
		{"empty", "", 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := truncateMiddle(tt.in, tt.n)
			require.True(t, utf8.ValidString(got), "never cuts inside a rune")
			require.LessOrEqual(t, utf8.RuneCountInString(got), tt.n)
		})
	}
}

// Cards and the status message are HTML and escape the title; lists and search are
// plain button text. A hostile title must be inert in every view.
func TestRender_hostileTitle(t *testing.T) {
	for _, title := range []string{"<b>x</b>", "a & b", "<script>alert(1)</script>"} {
		t.Run(title, func(t *testing.T) {
			doc := statusDoc(title, docsbot.BackupBackedUp)
			doc.ID = "d1"
			doc.CreatedAt = time.Date(2026, 3, 5, 0, 0, 0, 0, time.UTC)

			require.Contains(t, cardText(docsbot.Card{Doc: doc, Chosen: docsbot.ProviderGoogle}), "<b>"+html.EscapeString(title)+"</b>\n", "card is HTML: the title is escaped")
			require.NotContains(t, cardText(docsbot.Card{Doc: doc, Chosen: docsbot.ProviderGoogle}), "<b>"+title+"</b>")

			listText, listKB := renderCategoryPage(docsbot.CategoryPage{Category: docsbot.CatPassport, Docs: []docsbot.Document{doc}, Page: 1, Pages: 1, Total: 1})
			require.NotContains(t, listText, title)
			require.Equal(t, title, listKB.InlineKeyboard[0][0].Text, "buttons are plain text")

			_, foundKB := renderFound(docsbot.Found{Docs: []docsbot.Document{doc}})
			require.Equal(t, title, foundKB.InlineKeyboard[0][0].Text)

			failed := batchDoc(title, docsbot.CatWork, docsbot.BackupFailed, docsbot.BackupReasonQuota)
			status, _ := renderGoogleStatus(docsbot.StatusMessage{ID: "sm"}, []docsbot.Document{doc, failed}, nil)
			require.NotContains(t, status, title, "status message is HTML: the raw title must not appear")
			require.Equal(t, 2, strings.Count(status, html.EscapeString(truncateMiddle(title, listTitleRunes))))

			single, _ := renderSingleStatus(docsbot.StatusView{Message: docsbot.StatusMessage{ID: "sm"}, Lines: []docsbot.Document{doc}}, "", "")
			require.NotContains(t, single, title)
			require.Contains(t, single, html.EscapeString(title))
		})
	}
}

func TestPlural(t *testing.T) {
	tests := []struct {
		n    int
		want string
	}{
		{1, "файл"}, {2, "файла"}, {5, "файлов"}, {11, "файлов"},
		{21, "файл"}, {22, "файла"}, {25, "файлов"}, {111, "файлов"},
	}
	for _, tt := range tests {
		require.Equal(t, tt.want, plural(tt.n, "файл", "файла", "файлов"), "n=%d", tt.n)
	}
}

func TestTruncateMiddle(t *testing.T) {
	tests := []struct {
		name string
		in   string
		n    int
		want string
	}{
		{"short stays", "ВНЖ", 30, "ВНЖ"},
		{"exactly n stays", "абвгд", 5, "абвгд"},
		{"cyrillic keeps both ends", "Договор аренды квартиры 2026", 15, "Договор…ры 2026"},
		{"latin", "abcdefghijklmnopqrstuvwxyz", 10, "abcde…wxyz"},
		{"emoji is not split", "😀😀😀😀😀😀😀😀", 5, "😀😀…😀😀"},
		{"tiny limit falls back", "abcdef", 2, "a…"},
		{"end stays visible", "Справка о доходах за прошлый год № 12345", 20, "Справка о…д № 12345"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := truncateMiddle(tt.in, tt.n)
			require.Equal(t, tt.want, got)
			require.LessOrEqual(t, len([]rune(got)), tt.n)
		})
	}
}
