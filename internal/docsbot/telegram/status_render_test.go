package telegram

import (
	"cmp"
	"fmt"
	"html"
	"slices"
	"strings"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/emoji"
)

func statusDoc(title string, st docsbot.BackupStatus) docsbot.Document {
	return docsbot.Document{ID: "d", Title: title, Category: docsbot.CatPassport, BackupStatus: st, RemoteID: "F1", BackupProvider: docsbot.ProviderGoogle, BackupAccount: "a"}
}

// A single upload is a card with a live storage line; only its status message can
// repeat it, so the retry is there and nowhere else.
func TestRenderStatusMessage_single(t *testing.T) {
	const head = "🪪 <b>&lt;a&gt;.pdf</b>\nПаспорт и ID\n\n"
	folders := map[docsbot.Category]string{docsbot.CatPassport: "FOLD"}
	inYandex := func(d *docsbot.Document) {
		d.BackupStatus, d.BackupProvider, d.RemoteID = docsbot.BackupBackedUp, docsbot.ProviderYandex, "app:/Паспорт и ID/a.pdf"
	}
	separate := func(reason docsbot.BackupReason, remoteID string) func(*docsbot.Document) {
		return func(d *docsbot.Document) {
			d.BackupStatus, d.BackupReason, d.RemoteID = docsbot.BackupFailed, reason, remoteID
			d.BackupProvider, d.BackupAccount = docsbot.ProviderYandex, "a"
		}
	}
	const unknown = "⚠️ Не удалось проверить загрузку. Файл остался в Telegram. Проверь папку на Яндекс Диске. Возможно, копия уже там."
	yandexView := docsbot.StatusView{Chosen: docsbot.ProviderYandex, Active: true, Account: "a"}
	tests := []struct {
		name         string
		mod          func(*docsbot.Document) // changes to a queued upload
		view         docsbot.StatusView
		yandexFolder string
		want         string
		rows         [][]string
	}{
		{"queued", func(*docsbot.Document) {}, docsbot.StatusView{Chosen: docsbot.ProviderGoogle}, "",
			head + "☁️ Загружаю на Google Диск…", [][]string{{"📤 Прислать файл"}, {btnCardMore}}},
		{"uploaded, the folder is known", func(d *docsbot.Document) { d.BackupStatus = docsbot.BackupBackedUp },
			docsbot.StatusView{Chosen: docsbot.ProviderGoogle, Account: "a", FolderByCat: folders}, "",
			head + "☁️ Telegram · Google Диск", [][]string{{"📤 Прислать файл"}, {"Google Диск", btnCardMore}, {"📁 " + googleFolderBtn()}}},
		{"failed", func(d *docsbot.Document) {
			d.BackupStatus, d.BackupReason, d.BackupProvider, d.RemoteID = docsbot.BackupFailed, docsbot.BackupReasonQuota, "", ""
		}, docsbot.StatusView{Chosen: docsbot.ProviderGoogle, Active: true, Account: "a"}, "",
			head + "⚠️ Не удалось загрузить на Google Диск. Документ в Telegram на месте.",
			[][]string{{"📤 Прислать файл"}, {btnRetryUpload}, {btnCardMore}}},
		{"failed, and nothing can be uploaded now", func(d *docsbot.Document) {
			d.BackupStatus, d.BackupReason, d.BackupProvider, d.RemoteID = docsbot.BackupFailed, docsbot.BackupReasonRevoked, "", ""
		}, docsbot.StatusView{Chosen: docsbot.ProviderGoogle, Account: "a"}, "",
			head + "⚠️ Не удалось загрузить на Google Диск. Документ в Telegram на месте. Чтобы повторить загрузку, проверь облако в /settings.",
			[][]string{{"📤 Прислать файл"}, {btnCardMore}}},
		{"in Yandex while it is not configured: no links", inYandex,
			docsbot.StatusView{Chosen: docsbot.ProviderYandex, Account: "a", FolderByCat: folders}, "",
			head + "☁️ Telegram · Яндекс Диск", [][]string{{"📤 Прислать файл"}, {btnCardMore}}},
		{"in Yandex", inYandex, docsbot.StatusView{Chosen: docsbot.ProviderYandex, Account: "a"}, "Most Files",
			head + "☁️ Telegram · Яндекс Диск", [][]string{{"📤 Прислать файл"}, {btnCardOpenFolder, btnCardMore}}},
		{"a separate copy in Yandex: not named", separate(docsbot.BackupReasonIndependent, "app:/Копии Most/secret.pdf"), yandexView, "Most Files",
			head + "☁️ Telegram · Яндекс Диск", [][]string{{"📤 Прислать файл"}, {btnCardOpenFolder, btnCardMore}}},
		{"unknown Yandex outcome: the way to the copy, not its name", separate(docsbot.BackupReasonManual, "app:/Копии Most/secret.pdf"), yandexView, "Most Files",
			head + unknown, [][]string{{"📤 Прислать файл"}, {btnFindCopy}, {btnCardOpenFolder, btnCardMore}}},
		{"unknown Yandex outcome without a path: nothing to show", separate(docsbot.BackupReasonManual, ""), yandexView, "Most Files",
			head + unknown, [][]string{{"📤 Прислать файл"}, {btnCardOpenFolder, btnCardMore}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := statusDoc("<a>.pdf", docsbot.BackupPending)
			tt.mod(&doc)
			tt.view.Message = docsbot.StatusMessage{ID: "sm", Kind: docsbot.StatusSingle}
			tt.view.Lines = []docsbot.Document{doc}

			text, kb := renderStatusMessage(tt.view, tt.yandexFolder, "")

			require.Equal(t, tt.want, glyphs(text))
			require.Equal(t, tt.rows, labels(kb))
			for _, row := range kb.InlineKeyboard {
				if row[0].Text == btnRetryUpload {
					require.Equal(t, "d:rsm:sm", row[0].CallbackData)
				}
			}
		})
	}

	text, _ := renderGoogleStatus(docsbot.StatusMessage{ID: "sm", Kind: docsbot.StatusSingle},
		[]docsbot.Document{statusDoc("a", docsbot.BackupPending), statusDoc("b", docsbot.BackupPending)}, nil)
	require.True(t, strings.HasPrefix(glyphs(text), "☁️ <b>Загружаю на Google Диск</b>\n"), "more than one line falls back to a batch")
}

// renderGoogleStatus renders a status message of a user whose chosen cloud is Google Drive.
func renderGoogleStatus(sm docsbot.StatusMessage, lines []docsbot.Document, folders map[docsbot.Category]string) (string, *models.InlineKeyboardMarkup) {
	return renderStatusMessage(docsbot.StatusView{Message: sm, Lines: lines, FolderByCat: folders, Chosen: docsbot.ProviderGoogle, Active: true, Account: "a"}, "", "")
}

func batchDoc(title string, cat docsbot.Category, st docsbot.BackupStatus, reason docsbot.BackupReason) docsbot.Document {
	doc := docsbot.Document{ID: "d", Title: title, Status: docsbot.StatusSaved, Kind: docsbot.KindDocument, Category: cat, BackupStatus: st, BackupReason: reason}
	if st == docsbot.BackupBackedUp {
		doc.BackupProvider, doc.BackupAccount = docsbot.ProviderGoogle, "a"
	}
	return doc
}

// batchOf repeats a document n times.
func batchOf(n int, doc docsbot.Document) []docsbot.Document {
	return slices.Repeat([]docsbot.Document{doc}, n)
}

func photo(doc docsbot.Document) docsbot.Document {
	doc.Kind = docsbot.KindPhoto
	return doc
}

var batchMsg = docsbot.StatusMessage{ID: "sm", Kind: docsbot.StatusBatch}

func buttonTexts(rows [][]models.InlineKeyboardButton) [][]string {
	out := make([][]string, len(rows))
	for i, r := range rows {
		for _, b := range r {
			out[i] = append(out[i], b.Text)
		}
	}
	return out
}

// While uploads run the message says what was saved and how many files are
// confirmed in the cloud; a failed one is over, but not uploaded.
func TestRenderStatusMessage_running(t *testing.T) {
	pending := batchDoc("Акт", docsbot.CatWork, docsbot.BackupPending, "")
	uploading := batchDoc("Акт", docsbot.CatWork, docsbot.BackupUploading, "")
	done := batchDoc("Акт", docsbot.CatWork, docsbot.BackupBackedUp, "")
	inbox, auto, unsaved := pending, pending, pending
	inbox.Category, auto.Category, unsaved.Status = docsbot.CatInbox, docsbot.CatAuto, docsbot.StatusPending
	const head = "☁️ <b>Загружаю на Google Диск</b>\n\n"
	const quoted = "\n\n📁 Работа · %d\n<blockquote expandable>%s</blockquote>"
	tests := []struct {
		name     string
		kind     docsbot.StatusKind // "" is a batch
		lines    []docsbot.Document
		want     string
		wantRows [][]string
	}{
		{name: "one document", lines: batchOf(1, pending),
			want: head + "<b>Сохранил 1 документ в категории «Работа».</b>\nЗагрузил 0 из 1\n▱▱▱▱▱▱▱"},
		{name: "photos of one category", lines: append(batchOf(2, photo(pending)), batchOf(2, photo(done))...),
			want: head + "<b>Сохранил 4 фото в категории «Работа».</b>\nЗагрузил 2 из 4\n▰▰▰▱▱▱▱" + fmt.Sprintf(quoted, 2, "• Акт\n• Акт")},
		{name: "one photo", lines: batchOf(1, photo(pending)),
			want: head + "<b>Сохранил 1 фото в категории «Работа».</b>\nЗагрузил 0 из 1\n▱▱▱▱▱▱▱"},
		{name: "a photo among documents", lines: append(batchOf(4, uploading), photo(pending)),
			want: head + "<b>Сохранил 5 документов в категории «Работа».</b>\nЗагрузил 0 из 5\n▱▱▱▱▱▱▱"},
		{name: "several categories", lines: append(batchOf(2, pending), auto),
			want: head + "<b>Сохранил 3 документа в разных категориях.</b>\nЗагрузил 0 из 3\n▱▱▱▱▱▱▱"},
		{name: "inbox", lines: batchOf(2, inbox),
			want: head + "<b>Сохранил 2 документа во «Входящие».</b>\nЗагрузил 0 из 2\n▱▱▱▱▱▱▱"},
		{name: "one of them is not saved", lines: append(batchOf(2, pending), unsaved),
			want: head + "<b>Сохранил 2 документа в категории «Работа».</b>\nЗагрузил 0 из 3\n▱▱▱▱▱▱▱"},
		{name: "none is saved", lines: batchOf(2, unsaved), want: head + "Загрузил 0 из 2\n▱▱▱▱▱▱▱"},
		{name: "a transfer saves nothing", kind: docsbot.StatusTransfer, lines: append(batchOf(1, pending), done),
			want: head + "Загрузил 1 из 2\n▰▰▰▱▱▱▱" + fmt.Sprintf(quoted, 1, "• Акт")},
		{name: "a failure is not counted as uploaded and can be repeated at once",
			lines: []docsbot.Document{pending, done, batchDoc("Скан", docsbot.CatWork, docsbot.BackupFailed, docsbot.BackupReasonQuota)},
			want: head + "<b>Сохранил 3 документа в категории «Работа».</b>\nЗагрузил 1 из 3\n▰▰▱▱▱▱▱\n\n" +
				"<b>Не загрузил «Скан»</b>\nНа Google Диске нет места. Освободи место и повтори загрузку." + fmt.Sprintf(quoted, 1, "• Акт"),
			wantRows: [][]string{{"Повторить загрузку (1)"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sm := batchMsg
			sm.Kind = cmp.Or(tt.kind, sm.Kind)

			text, kb := renderGoogleStatus(sm, tt.lines, nil)

			require.Equal(t, tt.want, glyphs(text))
			if tt.wantRows == nil {
				require.Nil(t, kb, "nothing to press while uploads run")
				return
			}
			require.Equal(t, tt.wantRows, labels(kb))
		})
	}
}

func TestRenderStatusMessage_progressBar(t *testing.T) {
	tests := []struct {
		name      string
		done, all int
		wantBar   string
	}{
		{"none of seven", 0, 7, "▱▱▱▱▱▱▱"},
		{"three of seven", 3, 7, "▰▰▰▱▱▱▱"},
		{"six of seven stays below full", 6, 7, "▰▰▰▰▰▰▱"},
		{"one of three floors", 1, 3, "▰▰▱▱▱▱▱"},
		{"two of three floors", 2, 3, "▰▰▰▰▱▱▱"},
		{"one of many is still empty", 1, 100, "▱▱▱▱▱▱▱"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lines := append(batchOf(tt.done, batchDoc("d", docsbot.CatPassport, docsbot.BackupBackedUp, "")),
				batchOf(tt.all-tt.done, batchDoc("d", docsbot.CatPassport, docsbot.BackupPending, ""))...)
			text, kb := renderGoogleStatus(batchMsg, lines, nil)
			require.Contains(t, text, fmt.Sprintf("\n"+textStatusProgress+"\n%s", tt.done, tt.all, tt.wantBar))
			require.Nil(t, kb, "nothing to press while uploads run")
		})
	}
}

func TestRenderStatusMessage_plurals(t *testing.T) {
	tests := []struct {
		n         int
		documents string
	}{
		{1, "1 документ"}, {2, "2 документа"}, {5, "5 документов"}, {11, "11 документов"}, {21, "21 документ"},
	}
	for _, tt := range tests {
		t.Run(tt.documents, func(t *testing.T) {
			photos := fmt.Sprintf("%d фото", tt.n)
			render := func(st docsbot.BackupStatus, more ...docsbot.Document) (documents, photos string) {
				doc := batchDoc("d", docsbot.CatWork, st, "")
				documents, _ = renderGoogleStatus(batchMsg, append(batchOf(tt.n, doc), more...), nil)
				photos, _ = renderGoogleStatus(batchMsg, append(batchOf(tt.n, photo(doc)), more...), nil)
				return glyphs(documents), glyphs(photos)
			}

			gotDocuments, gotPhotos := render(docsbot.BackupPending)
			require.Contains(t, gotDocuments, "<b>Сохранил "+tt.documents+" в категории")
			require.Contains(t, gotPhotos, "<b>Сохранил "+photos+" в категории")

			gotDocuments, gotPhotos = render(docsbot.BackupBackedUp)
			require.Contains(t, gotDocuments, "<b>Загрузил "+tt.documents+" на Google Диск</b>")
			require.Contains(t, gotPhotos, "<b>Загрузил "+photos+" на Google Диск</b>")

			gotDocuments, gotPhotos = render(docsbot.BackupTooLarge)
			if tt.n == 1 {
				require.Contains(t, gotDocuments, "\nДокумент есть в Telegram.\n")
				require.Contains(t, gotPhotos, "\nДокумент есть в Telegram.\n")
				return
			}
			require.Contains(t, gotDocuments, "\nВсе "+tt.documents+" есть в Telegram.\n")
			require.Contains(t, gotDocuments, "<b>Только в Telegram: "+tt.documents+"</b>")
			require.Contains(t, gotPhotos, "\nВсе "+photos+" есть в Telegram.\n")
			require.Contains(t, gotPhotos, "<b>Только в Telegram: "+photos+"</b>")
		})
	}
}

// A batch without failures ends as a short summary: no titles, only where the
// documents are.
func TestRenderStatusMessage_done(t *testing.T) {
	const link = `<a href="https://drive.google.com/drive/folders/%s">%s</a>`
	in := func(cat docsbot.Category) docsbot.Document {
		return batchDoc("Имя", cat, docsbot.BackupBackedUp, "")
	}
	tests := []struct {
		name    string
		kind    docsbot.StatusKind
		lines   []docsbot.Document
		folders map[docsbot.Category]string
		want    string
	}{
		{
			name:    "one category with a folder link",
			kind:    docsbot.StatusBatch,
			lines:   batchOf(2, in(docsbot.CatPassport)),
			folders: map[docsbot.Category]string{docsbot.CatPassport: "FOLD"},
			want:    "☁️ <b>Загрузил 2 документа на Google Диск</b>\n\n📁 " + fmt.Sprintf(link, "FOLD", "Паспорт и ID") + " · 2",
		},
		{
			name:  "a transfer renders the same, folder unknown means no link",
			kind:  docsbot.StatusTransfer,
			lines: batchOf(1, in(docsbot.CatInsurance)),
			want:  "☁️ <b>Загрузил 1 документ на Google Диск</b>\n\n📁 Страховки · 1",
		},
		{
			name:    "categories follow the menu order, not the upload order",
			kind:    docsbot.StatusBatch,
			lines:   []docsbot.Document{in(docsbot.CatOther), in(docsbot.CatAuto), in(docsbot.CatPassport), in(docsbot.CatInbox)},
			folders: map[docsbot.Category]string{docsbot.CatAuto: "AUTO"},
			want: "☁️ <b>Загрузил 4 документа на Google Диск</b>\n\n" +
				"📁 Входящие · 1\n📁 Паспорт и ID · 1\n📁 " + fmt.Sprintf(link, "AUTO", "Авто") + " · 1\n📁 Другое · 1",
		},
		{
			name:  "a retired category folds into Другое",
			kind:  docsbot.StatusBatch,
			lines: []docsbot.Document{in("gone"), in(docsbot.CatOther)},
			want:  "☁️ <b>Загрузил 2 документа на Google Диск</b>\n\n📁 Другое · 2",
		},
		{
			name: "every document has been deleted since",
			kind: docsbot.StatusBatch,
			want: "Документов из этой загрузки здесь уже нет.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, kb := renderGoogleStatus(docsbot.StatusMessage{ID: "sm", Kind: tt.kind}, tt.lines, tt.folders)
			require.Equal(t, tt.want, glyphs(text))
			require.Equal(t, [][]string{{btnMyDocs}}, labels(kb))
			require.Equal(t, cbPrefix+actListBack, kb.InlineKeyboard[0][0].CallbackData)
		})
	}
}

func TestRenderStatusMessage_folderIDIsEscapedInLink(t *testing.T) {
	text, _ := renderGoogleStatus(batchMsg, batchOf(1, batchDoc("a", docsbot.CatWork, docsbot.BackupBackedUp, "")),
		map[docsbot.Category]string{docsbot.CatWork: `x"><i>`})
	require.NotContains(t, text, `"><i>`)
	require.Contains(t, text, "<a href=")
}

// A title goes in escaped once and cut in the middle, in the heading of a lone
// failure as in the lists.
func TestRenderStatusMessage_escapesAndTruncatesTitles(t *testing.T) {
	long := strings.Repeat("я", docsbot.MaxTitleRunes)
	tests := []struct{ name, title, want string }{
		{"markup", `<i>x</i> & "q"`, "&lt;i&gt;x&lt;/i&gt; &amp; &#34;q&#34;"},
		{"our own tag", emoji.Bell.Tag(), html.EscapeString(truncateMiddle(emoji.Bell.Tag(), listTitleRunes))},
		{"the longest", long, truncateMiddle(long, listTitleRunes)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			failed := batchDoc(tt.title, docsbot.CatWork, docsbot.BackupFailed, docsbot.BackupReasonQuota)
			gone := batchDoc(tt.title, docsbot.CatWork, docsbot.BackupNone, "")
			text, _ := renderGoogleStatus(batchMsg, []docsbot.Document{failed, gone, gone, batchDoc(tt.title, docsbot.CatWork, docsbot.BackupBackedUp, "")}, nil)

			require.Contains(t, text, "<b>Не загрузил «"+tt.want+"»</b>")
			require.Contains(t, text, "2 документа</b>\n• "+tt.want+"\n• "+tt.want)
			require.Contains(t, text, "<blockquote expandable>• "+tt.want+"</blockquote>")
			require.NotContains(t, text, tt.title)
		})
	}
}

// With the custom emoji off the message reads the same.
func TestRenderStatusMessage_plainForm(t *testing.T) {
	text, kb := renderGoogleStatus(batchMsg, []docsbot.Document{
		batchDoc("Скан", docsbot.CatWork, docsbot.BackupBackedUp, ""), batchDoc("Акт", docsbot.CatWork, docsbot.BackupFailed, docsbot.BackupReasonQuota),
	}, nil)
	require.Contains(t, text, emoji.Cloud.Tag()+" <b>На Google Диске")
	require.Contains(t, text, emoji.Folder.Tag()+" Работа · 1")

	text, kb = emoji.PlainForm(text, kb)

	require.NotContains(t, text, "tg-emoji")
	require.True(t, strings.HasPrefix(text, "☁️ <b>На Google Диске — 1 из 2</b>\n"), text)
	require.Contains(t, text, "\n📁 Работа · 1\n")
	require.Equal(t, [][]string{{"Повторить загрузку (1)"}, {btnMyDocs}}, buttonTexts(kb.InlineKeyboard))
}

// The uploaded titles are cut at ten per category, the failed ones are all named
// while they fit.
func TestRenderStatusMessage_manyTitlesAreCut(t *testing.T) {
	tests := []struct {
		n    int
		more string // the last line of the uploaded titles, "" when all of them are shown
	}{
		{10, ""},
		{11, "и ещё 1 документ"},
		{12, "и ещё 2 документа"},
		{15, "и ещё 5 документов"},
		{31, "и ещё 21 документ"},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.n), func(t *testing.T) {
			var lines []docsbot.Document
			for i := 1; i <= tt.n; i++ {
				lines = append(lines, batchDoc(fmt.Sprintf("ok%d", i), docsbot.CatWork, docsbot.BackupBackedUp, ""),
					batchDoc(fmt.Sprintf("bad%d", i), docsbot.CatWork, docsbot.BackupFailed, docsbot.BackupReasonQuota))
			}

			text, _ := renderGoogleStatus(batchMsg, lines, nil)

			require.Contains(t, text, fmt.Sprintf("• bad%d\nНа Google Диске нет места.", tt.n), "every failure is named")
			_, list, ok := strings.Cut(glyphs(text), fmt.Sprintf("📁 Работа · %d\n<blockquote expandable>", tt.n))
			require.True(t, ok, text)
			uploaded := strings.Split(strings.TrimSuffix(list, "</blockquote>"), "\n")
			require.Equal(t, "• ok10", uploaded[9])
			if tt.more == "" {
				require.Len(t, uploaded, tt.n)
				return
			}
			require.Len(t, uploaded, 11, "ten titles and the rest")
			require.Equal(t, tt.more, uploaded[10])
			require.NotContains(t, text, "ok11")
		})
	}
}

// Too much for one message: the uploaded titles go first, then the failed ones
// are cut, saying how many are left out. The header, every reason and the
// buttons stay.
func TestRenderStatusMessage_fitsTelegramLimit(t *testing.T) {
	hostile := strings.Repeat("&<>\"😀", 20)
	folders := map[docsbot.Category]string{}
	var uploaded []docsbot.Document
	for _, cat := range docsbot.KnownCategories() {
		folders[cat] = strings.Repeat("f", 33)
		uploaded = append(uploaded, batchOf(40, batchDoc(hostile, cat, docsbot.BackupBackedUp, ""))...)
	}
	failed := func(n int, title string) []docsbot.Document {
		return batchOf(n, batchDoc(title, docsbot.CatWork, docsbot.BackupFailed, docsbot.BackupReasonQuota))
	}
	everyTrouble := slices.Clone(uploaded)
	for _, tt := range troubleCases() {
		// An unknown outcome is Yandex's alone, whatever cloud is chosen now.
		if tt.chosen == "" || tt.doc.BackupReason == docsbot.BackupReasonManual {
			doc := tt.doc
			doc.Title = hostile
			everyTrouble = append(everyTrouble, batchOf(30, doc)...)
		}
	}
	const reason = "На Google Диске нет места. Освободи место и повтори загрузку."
	tests := []struct {
		name  string
		lines []docsbot.Document
		want  []string // parts of the text
		retry int
	}{
		{"failures at the end of the list are named", append(slices.Clone(uploaded), failed(30, "Акт")...),
			[]string{"На Google Диске — 480 из 510", "<b>Не загрузил 30 документов</b>\n" + strings.Repeat("• Акт\n", 30) + reason, "Работа</a> · 40"}, 30},
		{"more failures than fit", append(slices.Clone(uploaded), failed(500, "Акт приёмки работ за декабрь")...),
			[]string{"На Google Диске — 480 из 980", "<b>Не загрузил 500 документов</b>\n• Акт приёмки", "\nи ещё ", reason, "Работа</a> · 40"}, 500},
		{"every reason at once", everyTrouble,
			[]string{"На Google Диске — 480 из", reason, "/settings", "Загрузка не завершилась", "Возможно, копия уже там", "Файла нет на Google Диске:",
				"Файлы больше 20", "Аккаунт копии не проверен:", "Копия в другом аккаунте:", "Копия в другом облаке:", "\nи ещё "}, 180},
		{"still running", append(append(slices.Clone(uploaded), failed(30, "Акт")...), batchDoc("p", docsbot.CatWork, docsbot.BackupPending, "")),
			[]string{"Загрузил 480 из 511", strings.Repeat("• Акт\n", 30) + reason}, 30},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, kb := renderGoogleStatus(batchMsg, tt.lines, folders)

			noCloud, _ := renderStatusMessage(docsbot.StatusView{Message: batchMsg, Lines: tt.lines, FolderByCat: folders}, "", "")
			require.LessOrEqual(t, utf16Len(noCloud), statusTextLimit)
			require.Contains(t, noCloud, textRetryNeedsCloud)

			require.LessOrEqual(t, utf16Len(text), statusTextLimit)
			for _, part := range tt.want {
				require.Contains(t, text, part)
			}
			require.Equal(t, fmt.Sprintf("Повторить загрузку (%d)", tt.retry), labels(kb)[0][0])

			// Shown and left out add up to the count in the heading.
			for _, block := range strings.Split(text, "\n\n") {
				var total, hidden int
				if _, err := fmt.Sscanf(block, "<b>Не загрузил %d", &total); err != nil {
					continue
				}
				if _, more, ok := strings.Cut(block, "\nи ещё "); ok {
					_, err := fmt.Sscanf(more, "%d", &hidden)
					require.NoError(t, err)
				}
				require.Equal(t, total, strings.Count(block, "\n• ")+hidden)
			}
		})
	}
}
