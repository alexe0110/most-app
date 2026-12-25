package telegram

import (
	"fmt"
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

func TestRenderCategoryPage_driveBadge(t *testing.T) {
	backedUp := docsbot.Document{ID: "1", Title: "Backed", BackupStatus: docsbot.BackupBackedUp, BackupProvider: docsbot.ProviderGoogle}
	pending := docsbot.Document{ID: "2", Title: "Pending"}

	tests := []struct {
		name      string
		connected bool
		doc       docsbot.Document
		want      string
	}{
		{"backed up", true, backedUp, "☁️ 📄 Backed"},
		{"not backed up", true, pending, "📥 📄 Pending"},
		{"file deleted in drive", true, docsbot.Document{ID: "3", Title: "Gone", BackupStatus: docsbot.BackupBackedUp, BackupProvider: docsbot.ProviderGoogle, SyncStatus: docsbot.SyncMissing}, "📥 📄 Gone"},
		{"drive not connected", false, pending, "📄 Pending"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, kb := renderCategoryPage(docsbot.CategoryPage{
				Category: docsbot.CatOther, Docs: []docsbot.Document{tt.doc},
				Page: 1, Pages: 1, Total: 1, Storage: cloudIf(tt.connected),
			})
			require.NotContains(t, text, tt.doc.Title, "page text has no duplicated names")
			require.Contains(t, kb.InlineKeyboard[0][0].Text, tt.want)
			require.True(t, strings.HasPrefix(kb.InlineKeyboard[0][0].CallbackData, "d:oc:"))
		})
	}
}

func TestRenderCategoryPage_openCardData(t *testing.T) {
	doc := docsbot.Document{ID: "x1", Title: "Doc", CreatedAt: time.Date(2026, 3, 5, 0, 0, 0, 0, time.UTC)}
	_, kb := renderCategoryPage(docsbot.CategoryPage{
		Category: docsbot.CatAuto, Docs: []docsbot.Document{doc}, Page: 2, Pages: 3, Total: 1, Storage: docsbot.ProviderGoogle,
	})
	btn := kb.InlineKeyboard[0][0]
	require.Equal(t, "d:oc:x1:l:auto:2", btn.CallbackData)
	require.Equal(t, "📥 📄 Doc", btn.Text, "no date in the row")
}

func TestRenderFound_opensCards(t *testing.T) {
	text, kb := renderFound(docsbot.Found{Storage: docsbot.ProviderGoogle, Page: 1, Docs: []docsbot.Document{
		{ID: "x1", Title: "Паспорт", Category: docsbot.CatPassport},
	}})
	require.Equal(t, fmt.Sprintf(textFoundTitle, 1, pluralDocumentOne), text)
	btn := kb.InlineKeyboard[0][0]
	require.Equal(t, "📥 📄 Паспорт", btn.Text, "same row format as the list, no category")
	require.True(t, strings.HasPrefix(btn.CallbackData, "d:oc:"))
	require.True(t, strings.HasSuffix(btn.CallbackData, ":s:1"), "the card returns to this page")
	require.Len(t, kb.InlineKeyboard, 1, "a single page has no pager")

	text, kb = renderFound(docsbot.Found{Query: "привет"})
	require.Equal(t, fmt.Sprintf(textNothingFound, "привет"), text)
	require.Nil(t, kb)
}

func TestRenderCategoryPage_folderButton(t *testing.T) {
	tests := []struct {
		name     string
		folderID string
		chosen   docsbot.Provider
		want     bool
	}{
		{"with folder", "fld", docsbot.ProviderGoogle, true},
		{"without folder", "", docsbot.ProviderGoogle, false},
		{"yandex: no folder links", "fld", docsbot.ProviderYandex, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, kb := renderCategoryPage(docsbot.CategoryPage{
				Category: docsbot.CatOther, Page: 1, Pages: 1, FolderID: tt.folderID, Chosen: tt.chosen,
			})
			var found bool
			for _, row := range kb.InlineKeyboard {
				for _, btn := range row {
					if btn.Text == btnOpenCategoryFolder {
						found = true
						require.Equal(t, "https://drive.google.com/drive/folders/fld", btn.URL)
					}
				}
			}
			require.Equal(t, tt.want, found)
		})
	}
}

func TestRenderCategoryPage_folderRowAboveBack(t *testing.T) {
	_, kb := renderCategoryPage(docsbot.CategoryPage{Category: docsbot.CatOther, Page: 1, Pages: 1, FolderID: "fld", Chosen: docsbot.ProviderGoogle})
	rows := kb.InlineKeyboard
	require.GreaterOrEqual(t, len(rows), 2)
	require.Equal(t, btnOpenCategoryFolder, rows[len(rows)-2][0].Text)
	require.Equal(t, btnBackToCats, rows[len(rows)-1][0].Text)
}

func TestRender_longTitlesAreTruncated(t *testing.T) {
	long := strings.Repeat("Я", 200)
	_, kb := renderCategoryPage(docsbot.CategoryPage{
		Category: docsbot.CatOther, Docs: []docsbot.Document{{ID: "1", Title: long}}, Page: 1, Pages: 1, Total: 1,
	})
	btn := kb.InlineKeyboard[0][0].Text
	require.Contains(t, btn, "…")
	require.Less(t, len([]rune(btn)), 60)

	_, kb = renderFound(docsbot.Found{Docs: []docsbot.Document{{ID: "1", Title: long, Category: docsbot.CatOther}}})
	btn = kb.InlineKeyboard[0][0].Text
	require.Contains(t, btn, "…")
	require.Less(t, len([]rune(btn)), 70)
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
			require.Contains(t, listKB.InlineKeyboard[0][0].Text, truncate(title, 32), "buttons are plain text")

			_, foundKB := renderFound(docsbot.Found{Docs: []docsbot.Document{doc}})
			require.Contains(t, foundKB.InlineKeyboard[0][0].Text, truncate(title, 32))

			status, _ := renderGoogleStatus(docsbot.StatusMessage{ID: "sm"}, []docsbot.Document{doc, doc}, nil)
			require.NotContains(t, status, title, "status message is HTML: the raw title must not appear")
			require.Contains(t, status, html.EscapeString(truncateMiddle(title, listTitleRunes)))

			single, _ := renderSingleStatus(docsbot.StatusView{Message: docsbot.StatusMessage{ID: "sm"}, Lines: []docsbot.Document{doc}}, "")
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

func TestListLabel(t *testing.T) {
	const google, yandex = docsbot.ProviderGoogle, docsbot.ProviderYandex
	tests := []struct {
		name    string
		doc     docsbot.Document
		active  docsbot.Provider   // "" when no cloud is connected
		account docsbot.AccountKey // the active cloud's account, "" unknown
		want    string
	}{
		{"pdf in drive", docsbot.Document{Title: "ВНЖ", MIME: "application/pdf", Kind: docsbot.KindDocument, BackupStatus: docsbot.BackupBackedUp, BackupProvider: google, SyncStatus: docsbot.SyncOK}, google, "", "☁️ 📄 ВНЖ"},
		{"photo in telegram", docsbot.Document{Title: "Фото", Kind: docsbot.KindPhoto}, google, "", "📥 🖼 Фото"},
		{"image document", docsbot.Document{Title: "Скан", MIME: "image/png", Kind: docsbot.KindDocument}, google, "", "📥 🖼 Скан"},
		{"drive file deleted", docsbot.Document{Title: "Договор", MIME: "application/pdf", BackupStatus: docsbot.BackupBackedUp, BackupProvider: google, SyncStatus: docsbot.SyncMissing}, google, "", "📥 📄 Договор"},
		{"drive sync pending still cloud", docsbot.Document{Title: "Х", BackupStatus: docsbot.BackupBackedUp, BackupProvider: google, SyncStatus: docsbot.SyncPending}, google, "", "☁️ 📄 Х"},
		{"not connected: no storage icon", docsbot.Document{Title: "Скан", MIME: "image/png", Kind: docsbot.KindDocument}, "", "", "🖼 Скан"},
		{"not connected, file in drive keeps its icon", docsbot.Document{Title: "ВНЖ", BackupStatus: docsbot.BackupBackedUp, BackupProvider: google, SyncStatus: docsbot.SyncOK}, "", "", "☁️ 📄 ВНЖ"},
		{"too large", docsbot.Document{Title: "Огромный", BackupStatus: docsbot.BackupTooLarge}, google, "", "📥 📄 Огромный"},
		{"in the active yandex", docsbot.Document{Title: "ВНЖ", BackupStatus: docsbot.BackupBackedUp, BackupProvider: yandex, BackupAccount: "a", SyncStatus: docsbot.SyncOK}, yandex, "a", "☁️ 📄 ВНЖ"},
		{"in google while yandex is active", docsbot.Document{Title: "ВНЖ", BackupStatus: docsbot.BackupBackedUp, BackupProvider: google, SyncStatus: docsbot.SyncOK}, yandex, "", "⛅ 📄 ВНЖ"},
		{"in another cloud but its file is gone", docsbot.Document{Title: "ВНЖ", BackupStatus: docsbot.BackupBackedUp, BackupProvider: google, SyncStatus: docsbot.SyncMissing}, yandex, "", "📥 📄 ВНЖ"},
		{"failed upload with an old provider is still telegram-only", docsbot.Document{Title: "Х", BackupStatus: docsbot.BackupFailed, BackupProvider: google}, yandex, "", "📥 📄 Х"},
		{"in the other cloud, google active", docsbot.Document{Title: "Х", BackupStatus: docsbot.BackupBackedUp, BackupProvider: yandex, SyncStatus: docsbot.SyncOK}, google, "", "⛅ 📄 Х"},
		{"in the other cloud, sync pending", docsbot.Document{Title: "Х", BackupStatus: docsbot.BackupBackedUp, BackupProvider: yandex, SyncStatus: docsbot.SyncPending}, google, "", "⛅ 📄 Х"},
		{"in the other cloud, none active", docsbot.Document{Title: "Х", BackupStatus: docsbot.BackupBackedUp, BackupProvider: yandex, SyncStatus: docsbot.SyncOK}, "", "", "☁️ 📄 Х"},
		{"in the active account", docsbot.Document{Title: "Х", BackupStatus: docsbot.BackupBackedUp, BackupProvider: google, BackupAccount: "a", SyncStatus: docsbot.SyncOK}, google, "a", "☁️ 📄 Х"},
		{"in another account of the active cloud", docsbot.Document{Title: "Х", BackupStatus: docsbot.BackupBackedUp, BackupProvider: google, BackupAccount: "b", SyncStatus: docsbot.SyncOK}, google, "a", "⛅ 📄 Х"},
		{"unverified copy counts as the active account's", docsbot.Document{Title: "Х", BackupStatus: docsbot.BackupBackedUp, BackupProvider: google, SyncStatus: docsbot.SyncOK}, google, "a", "☁️ 📄 Х"},
		{"unknown active account proves nothing", docsbot.Document{Title: "Х", BackupStatus: docsbot.BackupBackedUp, BackupProvider: google, BackupAccount: "b", SyncStatus: docsbot.SyncOK}, google, "", "☁️ 📄 Х"},
		{"another account's missing file is telegram-only", docsbot.Document{Title: "Х", BackupStatus: docsbot.BackupBackedUp, BackupProvider: google, BackupAccount: "b", SyncStatus: docsbot.SyncMissing}, google, "a", "📥 📄 Х"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, listLabel(tt.doc, activeCloud(tt.active, tt.account)))
		})
	}
}

func TestRenderCategoryPage_sameRowAsSearch(t *testing.T) {
	doc := docsbot.Document{ID: "1", Title: "Договор аренды квартиры на Абая 2026", Category: docsbot.CatRealty}
	_, list := renderCategoryPage(docsbot.CategoryPage{Category: docsbot.CatRealty, Docs: []docsbot.Document{doc}, Page: 1, Pages: 1, Total: 1})
	_, found := renderFound(docsbot.Found{Docs: []docsbot.Document{doc}})
	require.Equal(t, list.InlineKeyboard[0][0].Text, found.InlineKeyboard[0][0].Text)
	require.LessOrEqual(t, len([]rune(list.InlineKeyboard[0][0].Text)), 36)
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

func TestRenderCatalog_layout(t *testing.T) {
	counts := []docsbot.CategoryCount{
		{Category: docsbot.CatPassport, Count: 2},
		{Category: docsbot.CatAuto, Count: 1},
		{Category: docsbot.CatWork, Count: 3},
		{Category: docsbot.CatOther, Count: 4},
	}
	categories := [][]string{{"Паспорт и ID (2)", "Авто (1)"}, {"Работа (3)"}, {"Другое (4)"}}
	inbox := []string{"📨 Входящие (5)"}
	tests := []struct {
		name string
		c    docsbot.Catalog
		want [][]string // button texts by row
	}{
		{"categories two per row, Other alone", docsbot.Catalog{Counts: counts}, categories},
		{"Inbox is its own first row", docsbot.Catalog{Counts: counts, Inbox: 5}, append([][]string{inbox}, categories...)},
		{"Inbox alone is not an empty catalog", docsbot.Catalog{Inbox: 5}, [][]string{inbox}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, kb := renderCatalog(tt.c)

			require.Equal(t, textCatalogTitle, text)
			var got [][]string
			for _, row := range kb.InlineKeyboard {
				var texts []string
				for _, btn := range row {
					texts = append(texts, btn.Text)
				}
				got = append(got, texts)
			}
			require.Equal(t, tt.want, got)
			if tt.c.Inbox > 0 {
				require.Equal(t, "d:lc:inbox:1", kb.InlineKeyboard[0][0].CallbackData)
			}
			if len(tt.c.Counts) > 0 {
				require.Equal(t, "d:lc:other:1", kb.InlineKeyboard[len(kb.InlineKeyboard)-1][0].CallbackData)
			}
		})
	}
}

// pluralCases are counts around every Russian plural boundary with the noun
// forms expected for "документ", "файл" and "изображение".
var pluralCases = []struct {
	n                    int
	document, file, imag string
}{
	{1, "документ", "файл", "изображение"},
	{2, "документа", "файла", "изображения"},
	{4, "документа", "файла", "изображения"},
	{5, "документов", "файлов", "изображений"},
	{11, "документов", "файлов", "изображений"},
	{12, "документов", "файлов", "изображений"},
	{21, "документ", "файл", "изображение"},
	{22, "документа", "файла", "изображения"},
	{25, "документов", "файлов", "изображений"},
	{101, "документ", "файл", "изображение"},
	{111, "документов", "файлов", "изображений"},
}

func TestRenderCounts_plural(t *testing.T) {
	for _, tt := range pluralCases {
		t.Run(fmt.Sprint(tt.n), func(t *testing.T) {
			want := fmt.Sprintf("%d %s", tt.n, tt.document)

			docs := make([]docsbot.Document, tt.n)
			for i := range docs {
				docs[i] = docsbot.Document{ID: docsbot.DocumentID(fmt.Sprint(i)), Title: "Док"}
			}
			found, _ := renderFound(docsbot.Found{Docs: docs})
			require.Equal(t, strings.Replace(textFoundTitle, "%d %s", want, 1), found)

			page, _ := renderCategoryPage(docsbot.CategoryPage{Category: docsbot.CatPassport, Total: tt.n, Page: 1, Pages: 1})
			require.Equal(t, docsbot.CatPassport.Label()+" · "+want, page)

			catalog, _ := renderCatalog(docsbot.Catalog{
				Counts:     []docsbot.CategoryCount{{Category: docsbot.CatPassport, Count: tt.n}},
				NotInDrive: tt.n,
				Storage:    docsbot.ProviderGoogle,
			})
			require.Contains(t, catalog, fmt.Sprintf(textNotInDrive, tt.n, tt.document, cloudGoogleLoc))
		})
	}
}

func TestRenderCatalog_notInDriveLine(t *testing.T) {
	counts := []docsbot.CategoryCount{{Category: docsbot.CatPassport, Count: 3}}
	tests := []struct {
		name string
		c    docsbot.Catalog
		line bool
	}{
		{"drive connected, some not uploaded", docsbot.Catalog{Counts: counts, NotInDrive: 2, Storage: docsbot.ProviderGoogle}, true},
		{"drive connected, all uploaded", docsbot.Catalog{Counts: counts, Storage: docsbot.ProviderGoogle}, false},
		{"drive not connected: everything is in Telegram, nothing to say", docsbot.Catalog{Counts: counts, NotInDrive: 3}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, kb := renderCatalog(tt.c)
			require.Equal(t, tt.line, strings.Contains(text, "ещё не на Google Диске"), text)
			var transfer bool
			for _, row := range kb.InlineKeyboard {
				for _, btn := range row {
					transfer = transfer || btn.CallbackData == docCB(actTransfer, "")
				}
			}
			require.Equal(t, tt.line, transfer, "the transfer button goes with the line")
		})
	}
}

func TestRenderFound_driveIcons(t *testing.T) {
	telegramOnly := docsbot.Document{ID: "t", Title: "Только тут"}
	inDrive := docsbot.Document{ID: "d", Title: "В диске", BackupStatus: docsbot.BackupBackedUp, BackupProvider: docsbot.ProviderGoogle, SyncStatus: docsbot.SyncOK}
	tests := []struct {
		name      string
		connected bool
		want      []string
	}{
		{"drive off: no storage icons at all", false, []string{"📄 Только тут", "☁️ 📄 В диске"}},
		{"drive on: telegram-only is marked", true, []string{"📥 📄 Только тут", "☁️ 📄 В диске"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, kb := renderFound(docsbot.Found{Storage: cloudIf(tt.connected), Docs: []docsbot.Document{telegramOnly, inDrive}})
			page := docsbot.CategoryPage{Storage: cloudIf(tt.connected), Docs: []docsbot.Document{telegramOnly, inDrive}, Total: 2, Page: 1, Pages: 1}
			_, pageKB := renderCategoryPage(page)
			for i, want := range tt.want {
				require.Equal(t, want, kb.InlineKeyboard[i][0].Text)
				require.Equal(t, want, pageKB.InlineKeyboard[i][0].Text)
			}
		})
	}
}

func TestRenderFound_queryIsEscapedOnce(t *testing.T) {
	tests := []struct {
		name  string
		query string
		want  string // the query in the text
	}{
		{"markup characters", "<b>&", "&lt;b&gt;&amp;"},
		{"quotes", `«ё"'`, "«ё&#34;&#39;"},
		{"percent verbs", "%s %d %v", "%s %d %v"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, kb := renderFound(docsbot.Found{Query: tt.query})
			require.Equal(t, fmt.Sprintf(textNothingFound, tt.want), text)
			require.Nil(t, kb)
		})
	}
}

// cloudIf is the active cloud of a connected user (Google), "" otherwise.
func cloudIf(connected bool) docsbot.Provider {
	if connected {
		return docsbot.ProviderGoogle
	}
	return ""
}
