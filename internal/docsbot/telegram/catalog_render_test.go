package telegram

import (
	"fmt"
	"strings"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/emoji"
)

// everyCategory is a catalog where each regular category has n documents.
func everyCategory(n int) docsbot.Catalog {
	var c docsbot.Catalog
	for _, cat := range docsbot.AllCategories {
		c.Counts = append(c.Counts, docsbot.CategoryCount{Category: cat, Count: n})
	}
	return c
}

func TestRenderCatalog(t *testing.T) {
	counts := func(pairs ...any) []docsbot.CategoryCount {
		var out []docsbot.CategoryCount
		for i := 0; i < len(pairs); i += 2 {
			out = append(out, docsbot.CategoryCount{Category: pairs[i].(docsbot.Category), Count: pairs[i+1].(int)})
		}
		return out
	}
	all := func(n int, inbox, deadlines int) docsbot.Catalog {
		c := everyCategory(n)
		c.Inbox, c.Expiries = inbox, deadlines
		return c
	}
	tests := []struct {
		name  string
		c     docsbot.Catalog
		total int
		rows  [][]string
		data  []string // nil is not checked
	}{
		{"one document", docsbot.Catalog{Counts: counts(docsbot.CatAuto, 1)}, 1,
			[][]string{{"Авто · 1"}}, []string{"d:lc:auto:1"}},
		{"only «Входящие»", docsbot.Catalog{Inbox: 1}, 1,
			[][]string{{"📥 Входящие · 1"}}, []string{"d:lc:inbox:1"}},
		{"«Входящие» and deadlines: a deadline is no document of its own", docsbot.Catalog{Inbox: 2, Expiries: 2}, 2,
			[][]string{{"📥 Входящие · 2"}, {"📅 Сроки · 2"}}, []string{"d:lc:inbox:1", "d:rmu"}},
		{"ten documents, an odd category", docsbot.Catalog{Counts: counts(docsbot.CatInsurance, 4, docsbot.CatAuto, 5, docsbot.CatOther, 1)}, 10,
			[][]string{{"Страховки · 4", "Авто · 5"}, {"Другое · 1"}}, nil},
		{"eleven, an even number of categories: «Другое» has a pair", docsbot.Catalog{
			Counts: counts(docsbot.CatInsurance, 4, docsbot.CatAuto, 5, docsbot.CatWork, 1, docsbot.CatOther, 1)}, 11,
			[][]string{{"Страховки · 4", "Авто · 5"}, {"Работа · 1", "Другое · 1"}}, nil},
		{"a long label breaks a pair, not the order", docsbot.Catalog{
			Inbox: 1, Expiries: 1, Counts: counts(docsbot.CatCertificates, 2, docsbot.CatReceipts, 12, docsbot.CatAuto, 5, docsbot.CatWork, 1)}, 21,
			[][]string{{"📥 Входящие · 1"}, {"Справки · 2"}, {"Чеки и гарантии · 12"}, {"Авто · 5", "Работа · 1"}, {"📅 Сроки · 1"}},
			[]string{"d:lc:inbox:1", "d:lc:certificates:1", "d:lc:receipts:1", "d:lc:auto:1", "d:lc:work:1", "d:rmu"}},
		{"every category", all(2, 5, 3), 27, [][]string{
			{"📥 Входящие · 5"},
			{"Паспорт и ID · 2", "Справки · 2"}, {"Страховки · 2", "Недвижимость · 2"}, {"Чеки и гарантии · 2"},
			{"Авто · 2", "Медицина · 2"}, {"Путешествия · 2", "Учёба · 2"}, {"Работа · 2", "Другое · 2"},
			{"📅 Сроки · 3"},
		}, nil},
		{"every category, four digits", all(1234, 1000, 1500), 14574, [][]string{
			{"📥 Входящие · 1000"},
			{"Паспорт и ID · 1234"}, {"Справки · 1234", "Страховки · 1234"}, {"Недвижимость · 1234"}, {"Чеки и гарантии · 1234"},
			{"Авто · 1234", "Медицина · 1234"}, {"Путешествия · 1234"}, {"Учёба · 1234", "Работа · 1234"}, {"Другое · 1234"},
			{"📅 Сроки · 1500"},
		}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, kb := renderCatalog(tt.c)

			require.Equal(t, fmt.Sprintf("📁 <b>Мои документы · %d</b>\n🔍 Ищу по названию и категории. Напиши, например, «билет».", tt.total), glyphs(text))
			require.Equal(t, tt.rows, labels(kb))
			if tt.data != nil {
				require.Equal(t, tt.data, callbackDatas(kb.InlineKeyboard))
			}
		})
	}

	text, kb := renderCatalog(docsbot.Catalog{})
	require.Equal(t, "📁 <b>Пока нет документов. Пришли фото или файл.</b>", glyphs(text))
	require.Nil(t, kb)
}

func TestRenderCategoryPage(t *testing.T) {
	const more, back = "Папка на Google Диске", "К категориям"
	doc := func(title string) docsbot.Document {
		return docsbot.Document{ID: docsbot.DocumentID(title), Title: title}
	}
	tests := []struct {
		name string
		page docsbot.CategoryPage
		text string
		rows [][]string
		data []string
	}{
		{"the only page", docsbot.CategoryPage{Category: docsbot.CatTravel, Docs: []docsbot.Document{doc("b"), doc("a")}, Page: 1, Pages: 1, Total: 2},
			"✈️ <b>Путешествия · 2</b>\nСначала новые", [][]string{{"b"}, {"a"}, {back}},
			[]string{"d:oc:b:l:travel:1", "d:oc:a:l:travel:1", "d:lb"}},
		{"a middle page with a folder", docsbot.CategoryPage{Category: docsbot.CatPassport, Docs: []docsbot.Document{doc("a")}, Page: 2, Pages: 3, Total: 21,
			Chosen: docsbot.ProviderGoogle, FolderID: "fld"},
			"🪪 <b>Паспорт и ID · 21</b>\nСначала новые", [][]string{{"a"}, {"◀", "2/3", "▶"}, {"📁 " + more}, {back}},
			[]string{"d:oc:a:l:passport:2", "d:lc:passport:1", "d:noop", "d:lc:passport:3", "", "d:lb"}},
		{"no folder links in Yandex", docsbot.CategoryPage{Category: docsbot.CatInbox, Docs: []docsbot.Document{doc("a")}, Page: 1, Pages: 1, Total: 1,
			Chosen: docsbot.ProviderYandex, FolderID: "fld"},
			"📥 <b>Входящие · 1</b>\nСначала новые", [][]string{{"a"}, {back}}, []string{"d:oc:a:l:inbox:1", "d:lb"}},
		{"the last document is gone", docsbot.CategoryPage{Category: docsbot.CatWork, Page: 1, Pages: 1},
			"💼 <b>Работа</b>\nЗдесь нет документов.", [][]string{{back}}, []string{"d:lb"}},
		{"a retired category reads as other", docsbot.CategoryPage{Category: "contracts", Docs: []docsbot.Document{doc("a")}, Page: 1, Pages: 1, Total: 1},
			"📁 <b>Другое · 1</b>\nСначала новые", [][]string{{"a"}, {back}}, []string{"d:oc:a:l:contracts:1", "d:lb"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, kb := renderCategoryPage(tt.page)

			require.Equal(t, tt.text, glyphs(text))
			require.Equal(t, tt.rows, labels(kb))
			require.Equal(t, tt.data, callbackDatas(kb.InlineKeyboard))
			for _, row := range kb.InlineKeyboard {
				if strings.Contains(row[0].Text, more) {
					require.Equal(t, "https://drive.google.com/drive/folders/fld", row[0].URL)
				}
			}
		})
	}
}

func TestRenderFound(t *testing.T) {
	const back = "К категориям"
	docs := func(n int) (out []docsbot.Document) {
		for i := range n {
			out = append(out, docsbot.Document{ID: docsbot.DocumentID(fmt.Sprint(i)), Title: fmt.Sprintf("Билет %d", i)})
		}
		return out
	}
	rows := func(n int, tail ...[]string) (out [][]string) {
		for _, d := range docs(n) {
			out = append(out, []string{d.Title})
		}
		return append(out, tail...)
	}
	const hint = "\nИщу по названию и категории. Попробуй запрос короче или открой /list."
	tests := []struct {
		name  string
		found docsbot.Found
		text  string
		rows  [][]string
	}{
		{"one page: the total is known", docsbot.Found{Docs: docs(3), Page: 1},
			"🔍 <b>Нашёл 3 документа</b>", rows(3, []string{back})},
		{"a full page and no more", docsbot.Found{Docs: docs(10), Page: 1},
			"🔍 <b>Нашёл 10 документов</b>", rows(10, []string{back})},
		{"more exist, how many is not known", docsbot.Found{Docs: docs(10), Page: 1, More: true},
			"🔍 <b>Нашёл больше 10 — показаны 1–10</b>", rows(10, []string{"1", "▶"}, []string{back})},
		{"second page, more exist", docsbot.Found{Docs: docs(10), Page: 2, More: true},
			"🔍 <b>Нашёл больше 20 — показаны 11–20</b>", rows(10, []string{"◀", "2", "▶"}, []string{back})},
		{"the last page tells the total", docsbot.Found{Docs: docs(2), Page: 2},
			"🔍 <b>Нашёл 12 документов — показаны 11–12</b>", rows(2, []string{"◀", "2"}, []string{back})},
		{"nothing found", docsbot.Found{Query: "диплом", Page: 1},
			"🔍 <b>Ничего не нашёл по запросу «диплом»</b>" + hint, [][]string{{back}}},
		{"nothing found by markup", docsbot.Found{Query: `<b>&"'`, Page: 1},
			"🔍 <b>Ничего не нашёл по запросу «&lt;b&gt;&amp;&#34;&#39;»</b>" + hint, [][]string{{back}}},
		{"nothing found by format verbs", docsbot.Found{Query: "%s %d %v", Page: 1},
			"🔍 <b>Ничего не нашёл по запросу «%s %d %v»</b>" + hint, [][]string{{back}}},
		{"a huge query is shortened before it is escaped", docsbot.Found{Query: strings.Repeat("&", 100), Page: 1},
			"🔍 <b>Ничего не нашёл по запросу «" + strings.Repeat("&amp;", 59) + "…»</b>" + hint, [][]string{{back}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, kb := renderFound(tt.found)

			require.Equal(t, tt.text, glyphs(text))
			require.Equal(t, tt.rows, labels(kb))
			data := callbackDatas(kb.InlineKeyboard)
			require.Equal(t, "d:lb", data[len(data)-1])
			for i := range tt.found.Docs {
				require.Equal(t, fmt.Sprintf("d:oc:%d:s:%d", i, tt.found.Page), data[i], "the card returns to this page")
			}
		})
	}

	text, kb := renderFound(docsbot.Found{BlankQuery: true})
	require.Equal(t, textSearchHint, text)
	require.Nil(t, kb)
}

func TestFoundTitle_plural(t *testing.T) {
	for n, want := range map[int]string{
		1: "1 документ", 2: "2 документа", 5: "5 документов", 11: "11 документов", 12: "12 документов", 21: "21 документ",
		22: "22 документа", 25: "25 документов", 101: "101 документ", 111: "111 документов",
	} {
		require.Equal(t, "<b>Нашёл "+want+"</b>", foundTitle(docsbot.Found{Docs: make([]docsbot.Document, n)}))
	}
}

// The icon is only for a document that needs the user, and it is not what tells
// two buttons apart.
func TestDocumentRows_warnIcon(t *testing.T) {
	ok := docsbot.Document{ID: "1", Title: "Полис", MIME: "application/pdf", BackupStatus: docsbot.BackupBackedUp, SyncStatus: docsbot.SyncOK}
	gone := docsbot.Document{ID: "2", Title: "Полис", MIME: "image/png", BackupStatus: docsbot.BackupBackedUp, SyncStatus: docsbot.SyncMissing}
	failed := docsbot.Document{ID: "3", Title: "ВНЖ", BackupStatus: docsbot.BackupFailed}

	rows := documentRows([]docsbot.Document{ok, gone, failed}, "s", "1")

	require.Equal(t, [][]string{{"Полис · PDF"}, {"Полис · PNG"}, {"ВНЖ"}}, buttonTexts(rows))
	warn := emoji.Warn.On(models.InlineKeyboardButton{}).IconCustomEmojiID
	for i, icon := range []string{"", warn, warn} {
		require.Equal(t, icon, rows[i][0].IconCustomEmojiID)
	}
}
