package telegram

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
)

func TestDocumentLabels(t *testing.T) {
	const pdf, jpg = "application/pdf", "image/jpeg"
	doc := func(title, mime string, day int) docsbot.Document {
		return docsbot.Document{Title: title, MIME: mime, Kind: docsbot.KindDocument, CreatedAt: time.Date(2026, 3, day, 12, 0, 0, 0, time.UTC)}
	}
	photo := func(title string, day int) docsbot.Document {
		d := doc(title, "", day)
		d.Kind = docsbot.KindPhoto
		return d
	}
	// Two titles that differ only in the middle, which a button does not show.
	const longA, longB = "Договор аренды квартиры на улице Абая 2026", "Договор аренды квартиры на улице Сатпаева, Абая 2026"
	tests := []struct {
		name string
		docs []docsbot.Document
		want []string
	}{
		{"none", nil, []string{}},
		{"only the title, whatever the file and the copy", []docsbot.Document{doc("ВНЖ", pdf, 1), photo("Паспорт", 1)}, []string{"ВНЖ", "Паспорт"}},
		{"one title, two types", []docsbot.Document{doc("Бронь отеля", pdf, 1), doc("Билет", pdf, 1), doc("Бронь отеля", jpg, 1)},
			[]string{"Бронь отеля · PDF", "Билет", "Бронь отеля · JPG"}},
		{"a photo is a type", []docsbot.Document{photo("Чек", 1), doc("Чек", jpg, 1)}, []string{"Чек · Фото", "Чек · JPG"}},
		{"letter case tells nothing", []docsbot.Document{doc("чек", pdf, 1), doc("ЧЕК", jpg, 1)}, []string{"чек · PDF", "ЧЕК · JPG"}},
		{"one title, one type, two days", []docsbot.Document{doc("Чек", pdf, 12), doc("Чек", pdf, 5)}, []string{"Чек · 12.03.2026", "Чек · 05.03.2026"}},
		{"types not known", []docsbot.Document{doc("Чек", "", 12), doc("Чек", "video/mp4", 5)}, []string{"Чек · 12.03.2026", "Чек · 05.03.2026"}},
		{"one type not known", []docsbot.Document{doc("Чек", pdf, 12), doc("Чек", "", 5)}, []string{"Чек · 12.03.2026", "Чек · 05.03.2026"}},
		{"neither the type nor the day alone", []docsbot.Document{doc("Чек", pdf, 1), doc("Чек", pdf, 2), doc("Чек", jpg, 2), doc("Чек", "", 2)},
			[]string{"Чек · PDF · 01.03.2026", "Чек · PDF · 02.03.2026", "Чек · JPG · 02.03.2026", "Чек · 02.03.2026"}},
		{"nothing tells them apart", []docsbot.Document{doc("Чек", pdf, 1), doc("Акт", pdf, 1), doc("Чек", pdf, 1), doc("Акт", pdf, 1)},
			[]string{"Чек · №\u00a01", "Акт · №\u00a03", "Чек · №\u00a02", "Акт · №\u00a04"}},
		{"a long title", []docsbot.Document{doc(longA, pdf, 1)}, []string{"Договор аренды…лице Абая 2026"}},
		{"long titles equal once shortened", []docsbot.Document{doc(longA, pdf, 1), doc(longA[:len(longA)-4]+"2025", pdf, 1), doc("Договор аренды квартиры на лице Абая 2026", jpg, 1)},
			[]string{"Договор арен…е Абая 2026 · PDF", "Договор аренды…лице Абая 2025", "Договор арен…е Абая 2026 · JPG"}},
		{"long titles that differ where they are shown", []docsbot.Document{doc(longA, pdf, 1), doc(longB, pdf, 1)},
			[]string{"Договор аренды…лице Абая 2026", "Договор аренды…ева, Абая 2026"}},
		{"a title that reads like another's label", []docsbot.Document{doc("Чек", pdf, 1), doc("Чек", jpg, 1), doc("Чек · PDF", pdf, 1)},
			[]string{"Чек · №\u00a01", "Чек · JPG", "Чек · PDF · №\u00a02"}},
		{"a title that reads like a number", []docsbot.Document{doc("Чек", pdf, 1), doc("Чек", pdf, 1), doc("Чек · №\u00a02", pdf, 1)},
			[]string{"Чек · №\u00a01", "Чек · №\u00a03", "Чек · №\u00a02 · №\u00a04"}},
		{"markup and emoji are plain characters", []docsbot.Document{doc("<b>x</b> & 👩‍👧", pdf, 1), doc("<b>x</b> & 👩‍👧", jpg, 1)},
			[]string{"<b>x</b> & 👩‍👧 · PDF", "<b>x</b> & 👩‍👧 · JPG"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := documentLabels(tt.docs)

			require.Equal(t, tt.want, got)
			requireTellable(t, got, listTitleRunes)
		})
	}
}

// requireTellable checks that no two labels of a page read the same and that
// each fits its button.
func requireTellable(t *testing.T, labels []string, limit int) {
	t.Helper()
	seen := map[string]bool{}
	for _, l := range labels {
		require.False(t, seen[strings.ToLower(l)], "%q twice in %q", l, labels)
		seen[strings.ToLower(l)] = true
		require.LessOrEqual(t, utf8.RuneCountInString(l), limit, l)
	}
}

// A page of the longest titles, equal and nearly equal, with every mix of type
// and day: what tells the documents apart is never cut.
func TestDocumentLabels_fullPageStaysTellable(t *testing.T) {
	mimes := []string{"application/vnd.openxmlformats-officedocument.presentationml.presentation", "application/pdf", ""}
	for titles := 1; titles <= 10; titles++ {
		for days := 1; days <= 10; days++ {
			var docs []docsbot.Document
			for i := range 10 {
				title := []rune(strings.Repeat("Ж", docsbot.MaxTitleRunes))
				title[12+i%titles] = 'Щ' // kept on a button only while nothing is added
				docs = append(docs, docsbot.Document{Title: string(title), MIME: mimes[i%len(mimes)], Kind: docsbot.KindDocument,
					CreatedAt: time.Date(2026, 3, 1+i%days, 0, 0, 0, 0, time.UTC)})
			}
			t.Run(fmt.Sprintf("%d titles, %d days", titles, days), func(t *testing.T) {
				requireTellable(t, documentLabels(docs), listTitleRunes)
			})
		}
	}
}
