package telegram

import (
	"fmt"
	"strings"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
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
		}, docsbot.StatusView{Chosen: docsbot.ProviderGoogle, Account: "a"}, "",
			head + "⚠️ Не удалось загрузить на Google Диск. Документ в Telegram на месте.",
			[][]string{{"📤 Прислать файл"}, {btnRetryUpload}, {btnCardMore}}},
		{"in Yandex while it is not configured: no links", inYandex,
			docsbot.StatusView{Chosen: docsbot.ProviderYandex, Account: "a", FolderByCat: folders}, "",
			head + "☁️ Telegram · Яндекс Диск", [][]string{{"📤 Прислать файл"}, {btnCardMore}}},
		{"in Yandex", inYandex, docsbot.StatusView{Chosen: docsbot.ProviderYandex, Account: "a"}, "Most Files",
			head + "☁️ Telegram · Яндекс Диск", [][]string{{"📤 Прислать файл"}, {btnCardOpenFolder, btnCardMore}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := statusDoc("<a>.pdf", docsbot.BackupPending)
			tt.mod(&doc)
			tt.view.Message = docsbot.StatusMessage{ID: "sm", Kind: docsbot.StatusSingle}
			tt.view.Lines = []docsbot.Document{doc}

			text, kb := renderStatusMessage(tt.view, tt.yandexFolder)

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
	require.True(t, strings.HasPrefix(text, fmt.Sprintf(textStatusProgress, cloudGoogleAcc, 0, 2)), "more than one line falls back to a batch")
}

func TestRenderStatusMessage_tooLargeOnly(t *testing.T) {
	text, kb := renderGoogleStatus(batchMsg, []docsbot.Document{
		batchDoc("a", docsbot.CatWork, docsbot.BackupTooLarge, ""),
		batchDoc("b", docsbot.CatWork, docsbot.BackupTooLarge, ""),
	}, nil)
	require.Equal(t, fmt.Sprintf(textStatusPartial, 0, 2)+"\n\n📁 Работа · 2\n• ⚠️ a — больше 20\u00a0МБ\n• ⚠️ b — больше 20\u00a0МБ", text)
	require.NotNil(t, kb)
	require.Equal(t, [][]string{{btnMyDocs}}, buttonTexts(kb.InlineKeyboard), "nothing to retry")
}

func TestRenderStatusMessage_folderIDIsEscapedInLink(t *testing.T) {
	text, _ := renderGoogleStatus(batchMsg, []docsbot.Document{
		batchDoc("a", docsbot.CatWork, docsbot.BackupBackedUp, ""),
	}, map[docsbot.Category]string{docsbot.CatWork: `x"><b>`})
	require.NotContains(t, text, `"><b>`)
	require.Contains(t, text, "<a href=")
}

func TestStatusDonePlural(t *testing.T) {
	tests := []struct {
		n    int
		want string
	}{
		{1, "1 документ"}, {2, "2 документа"}, {4, "4 документа"}, {5, "5 документов"},
		{11, "11 документов"}, {12, "12 документов"}, {21, "21 документ"}, {22, "22 документа"},
		{101, "101 документ"}, {111, "111 документов"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			lines := make([]docsbot.Document, tt.n)
			for i := range lines {
				lines[i] = batchDoc("d", docsbot.CatWork, docsbot.BackupBackedUp, "")
			}
			text, _ := renderGoogleStatus(batchMsg, lines, nil)
			require.True(t, strings.HasPrefix(text, strings.Replace(textStatusDone, "%s %d %s", cloudGoogleAcc+" "+tt.want, 1)+"\n"), text)
		})
	}
}

// Worst case: every category full of long escaped titles, every error reason,
// a long folder id, still running. Header, quota hint and buttons must survive.
func TestRenderStatusMessage_worstCaseKeepsEssentials(t *testing.T) {
	folders := map[docsbot.Category]string{}
	var lines []docsbot.Document
	for _, cat := range docsbot.AllCategories {
		folders[cat] = strings.Repeat("f", 100)
		for i := 0; i < 300; i++ {
			lines = append(lines, batchDoc(strings.Repeat("&<>\"😀", 20), cat, docsbot.BackupBackedUp, ""))
		}
	}
	for _, r := range []docsbot.BackupReason{docsbot.BackupReasonQuota, docsbot.BackupReasonRevoked, docsbot.BackupReasonUnavailable} {
		lines = append(lines, batchDoc("x", docsbot.CatWork, docsbot.BackupFailed, r))
	}
	lines = append(lines, batchDoc("big", docsbot.CatWork, docsbot.BackupTooLarge, ""), batchDoc("p", docsbot.CatWork, docsbot.BackupPending, ""))

	text, kb := renderGoogleStatus(batchMsg, lines, folders)

	require.LessOrEqual(t, utf16Len(text), statusTextLimit)
	require.True(t, strings.HasPrefix(text, fmt.Sprintf(textStatusProgress+"\n", cloudGoogleAcc, len(lines)-1, len(lines))))
	require.Contains(t, text, googleQuotaHint())
	require.Contains(t, text, "и ещё")
	require.NotNil(t, kb)
	require.Equal(t, [][]string{{"🔁 Повторить (3)"}}, buttonTexts(kb.InlineKeyboard))
}

// renderGoogleStatus renders a status message of a user whose chosen cloud is Google Drive.
func renderGoogleStatus(sm docsbot.StatusMessage, lines []docsbot.Document, folders map[docsbot.Category]string) (string, *models.InlineKeyboardMarkup) {
	return renderStatusMessage(docsbot.StatusView{Message: sm, Lines: lines, FolderByCat: folders, Chosen: docsbot.ProviderGoogle, Account: "a"}, "")
}

// googleQuotaHint is the quota hint of a batch uploading to Google Drive.
func googleQuotaHint() string { return fmt.Sprintf(textStatusQuotaHint, cloudGoogleLoc) }

func batchDoc(title string, cat docsbot.Category, st docsbot.BackupStatus, reason docsbot.BackupReason) docsbot.Document {
	doc := docsbot.Document{ID: "d", Title: title, Category: cat, BackupStatus: st, BackupReason: reason}
	if st == docsbot.BackupBackedUp {
		doc.BackupProvider, doc.BackupAccount = docsbot.ProviderGoogle, "a"
	}
	return doc
}

var batchMsg = docsbot.StatusMessage{ID: "sm", Kind: docsbot.StatusBatch}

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
			var lines []docsbot.Document
			for i := 0; i < tt.all; i++ {
				st := docsbot.BackupPending
				if i < tt.done {
					st = docsbot.BackupBackedUp
				}
				lines = append(lines, batchDoc("d", docsbot.CatPassport, st, ""))
			}
			text, kb := renderGoogleStatus(batchMsg, lines, nil)
			require.True(t, strings.HasPrefix(text, fmt.Sprintf(textStatusProgress+"\n%s", cloudGoogleAcc, tt.done, tt.all, tt.wantBar)), text)
			require.Nil(t, kb, "nothing to press while uploads run")
		})
	}
}

func TestRenderStatusMessage_done(t *testing.T) {
	folders := map[docsbot.Category]string{docsbot.CatPassport: "FOLD"}
	tests := []struct {
		name    string
		kind    docsbot.StatusKind
		lines   []docsbot.Document
		folders map[docsbot.Category]string
		want    string
	}{
		{
			name:    "one category with folder link",
			kind:    docsbot.StatusBatch,
			lines:   []docsbot.Document{batchDoc("ВНЖ", docsbot.CatPassport, docsbot.BackupBackedUp, ""), batchDoc("Паспорт", docsbot.CatPassport, docsbot.BackupBackedUp, "")},
			folders: folders,
			want: "✅ Загрузил на Google Диск 2 документа\n\n" +
				`📁 <a href="https://drive.google.com/drive/folders/FOLD">Паспорт и ID</a> · 2` + "\n• ✅ ВНЖ\n• ✅ Паспорт",
		},
		{
			name:  "transfer renders the same, folder unknown means no link",
			kind:  docsbot.StatusTransfer,
			lines: []docsbot.Document{batchDoc("Полис", docsbot.CatInsurance, docsbot.BackupBackedUp, "")},
			want:  "✅ Загрузил на Google Диск 1 документ\n\n📁 Страховки · 1\n• ✅ Полис",
		},
		{
			name: "categories follow the menu order, not the upload order",
			kind: docsbot.StatusBatch,
			lines: []docsbot.Document{
				batchDoc("c", docsbot.CatOther, docsbot.BackupBackedUp, ""),
				batchDoc("b", docsbot.CatAuto, docsbot.BackupBackedUp, ""),
				batchDoc("a", docsbot.CatPassport, docsbot.BackupBackedUp, ""),
			},
			folders: map[docsbot.Category]string{docsbot.CatAuto: "AUTO"},
			want: "✅ Загрузил на Google Диск 3 документа\n\n" +
				"📁 Паспорт и ID · 1\n• ✅ a\n\n" +
				`📁 <a href="https://drive.google.com/drive/folders/AUTO">Авто</a> · 1` + "\n• ✅ b\n\n" +
				"📁 Другое · 1\n• ✅ c",
		},
		{
			name:  "a retired category folds into Другое",
			kind:  docsbot.StatusBatch,
			lines: []docsbot.Document{batchDoc("x", "gone", docsbot.BackupBackedUp, "")},
			want:  "✅ Загрузил на Google Диск 1 документ\n\n📁 Другое · 1\n• ✅ x",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, kb := renderGoogleStatus(docsbot.StatusMessage{ID: "sm", Kind: tt.kind}, tt.lines, tt.folders)
			require.Equal(t, tt.want, text)
			require.NotNil(t, kb)
			require.Equal(t, [][]string{{btnMyDocs}}, buttonTexts(kb.InlineKeyboard))
			require.Equal(t, cbPrefix+actListBack, kb.InlineKeyboard[0][0].CallbackData)
		})
	}
}

func TestRenderStatusMessage_failures(t *testing.T) {
	ok := batchDoc("ok", docsbot.CatWork, docsbot.BackupBackedUp, "")
	tests := []struct {
		name      string
		lines     []docsbot.Document
		want      string
		wantRows  [][]string
		wantRetry bool
		chosen    docsbot.Provider // "" keeps Google
	}{
		{
			name:     "partial failure: counted in the header, the line says why",
			lines:    []docsbot.Document{ok, batchDoc("bad", docsbot.CatWork, docsbot.BackupFailed, docsbot.BackupReasonQuota)},
			want:     fmt.Sprintf(textStatusPartial, 1, 2) + "\n\n" + googleQuotaHint() + "\n\n📁 Работа · 2\n• ✅ ok\n• ⚠️ bad — нет места на Google Диске",
			wantRows: [][]string{{"🔁 Повторить (1)", btnMyDocs}},
		},
		{
			name: "all failed: retry and my documents",
			lines: []docsbot.Document{
				batchDoc("a", docsbot.CatWork, docsbot.BackupFailed, docsbot.BackupReasonRevoked),
				batchDoc("b", docsbot.CatWork, docsbot.BackupFailed, docsbot.BackupReasonRevoked),
			},
			want:     fmt.Sprintf(textStatusPartial, 0, 2) + "\n\n📁 Работа · 2\n• ⚠️ a — доступ отозван\n• ⚠️ b — доступ отозван",
			wantRows: [][]string{{"🔁 Повторить (2)", btnMyDocs}},
		},
		{
			name: "empty or unknown reason reads as unavailable",
			lines: []docsbot.Document{
				batchDoc("a", docsbot.CatWork, docsbot.BackupFailed, ""),
				batchDoc("b", docsbot.CatWork, docsbot.BackupFailed, "weird"),
			},
			want:     fmt.Sprintf(textStatusPartial, 0, 2) + "\n\n📁 Работа · 2\n• ⚠️ a — Google Диск не отвечает\n• ⚠️ b — Google Диск не отвечает",
			wantRows: [][]string{{"🔁 Повторить (2)", btnMyDocs}},
		},
		{
			name: "every line has its own reason; the quota hint shows once",
			lines: []docsbot.Document{
				batchDoc("a", docsbot.CatWork, docsbot.BackupFailed, docsbot.BackupReasonUnavailable),
				batchDoc("b", docsbot.CatWork, docsbot.BackupFailed, docsbot.BackupReasonQuota),
				batchDoc("c", docsbot.CatWork, docsbot.BackupFailed, docsbot.BackupReasonQuota),
				batchDoc("d", docsbot.CatWork, docsbot.BackupTooLarge, ""),
			},
			want: fmt.Sprintf(textStatusPartial, 0, 4) + "\n\n" + googleQuotaHint() + "\n\n📁 Работа · 4\n" +
				"• ⚠️ a — Google Диск не отвечает\n• ⚠️ b — нет места на Google Диске\n• ⚠️ c — нет места на Google Диске\n• ⚠️ d — больше 20\u00a0МБ",
			wantRows: [][]string{{"🔁 Повторить (3)", btnMyDocs}},
		},
		{
			name:     "too large only: no quota hint, no retry",
			lines:    []docsbot.Document{ok, batchDoc("big", docsbot.CatWork, docsbot.BackupTooLarge, "")},
			want:     fmt.Sprintf(textStatusPartial, 1, 2) + "\n\n📁 Работа · 2\n• ✅ ok\n• ⚠️ big — больше 20\u00a0МБ",
			wantRows: [][]string{{btnMyDocs}},
		},
		{
			name:     "failures while others still run: progress header, retry only",
			lines:    []docsbot.Document{batchDoc("bad", docsbot.CatWork, docsbot.BackupFailed, docsbot.BackupReasonQuota), batchDoc("x", docsbot.CatWork, docsbot.BackupPending, "")},
			want:     fmt.Sprintf(textStatusProgress, cloudGoogleAcc, 1, 2) + "\n▰▰▰▱▱▱▱\n\n" + googleQuotaHint() + "\n\n📁 Работа · 2\n• ⚠️ bad — нет места на Google Диске\n• ⏳ x",
			wantRows: [][]string{{"🔁 Повторить (1)"}},
		},
		{
			name:   "yandex: the header, the hint and the reasons name it",
			chosen: docsbot.ProviderYandex,
			lines: []docsbot.Document{
				batchDoc("a", docsbot.CatWork, docsbot.BackupFailed, docsbot.BackupReasonQuota),
				batchDoc("b", docsbot.CatWork, docsbot.BackupFailed, docsbot.BackupReasonUnavailable),
				batchDoc("x", docsbot.CatWork, docsbot.BackupPending, ""),
			},
			want: "⏳ Загружаю на Яндекс Диск · 2 из 3\n▰▰▰▰▱▱▱\n\nОсвободи место на Яндекс Диске и нажми «Повторить».\n\n📁 Работа · 3\n" +
				"• ⚠️ a — нет места на Яндекс Диске\n• ⚠️ b — Яндекс Диск не отвечает\n• ⏳ x",
			wantRows: [][]string{{"🔁 Повторить (2)"}},
		},
		{
			name:     "no quota failure, no hint",
			lines:    []docsbot.Document{batchDoc("bad", docsbot.CatWork, docsbot.BackupFailed, docsbot.BackupReasonRevoked)},
			want:     fmt.Sprintf(textStatusPartial, 0, 1) + "\n\n📁 Работа · 1\n• ⚠️ bad — доступ отозван",
			wantRows: [][]string{{"🔁 Повторить (1)", btnMyDocs}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			chosen := tt.chosen
			if chosen == "" {
				chosen = docsbot.ProviderGoogle
			}
			for i := range tt.lines {
				if tt.lines[i].BackupStatus == docsbot.BackupBackedUp {
					tt.lines[i].BackupProvider = chosen
				}
			}
			text, kb := renderStatusMessage(docsbot.StatusView{Message: batchMsg, Lines: tt.lines, Chosen: chosen, Account: "a"}, "")
			require.Equal(t, tt.want, text)
			require.NotNil(t, kb)
			require.Equal(t, tt.wantRows, buttonTexts(kb.InlineKeyboard))
			if len(tt.wantRows[0]) > 0 && strings.HasPrefix(tt.wantRows[0][0], "🔁") {
				require.Equal(t, "d:rsm:sm", kb.InlineKeyboard[0][0].CallbackData)
			}
		})
	}
}

func TestRenderStatusMessage_mixedStatesPerDocument(t *testing.T) {
	text, _ := renderGoogleStatus(batchMsg, []docsbot.Document{
		batchDoc("Анализ крови", docsbot.CatMedical, docsbot.BackupBackedUp, ""),
		batchDoc("Снимок", docsbot.CatMedical, docsbot.BackupUploading, ""),
		batchDoc("Рецепт", docsbot.CatMedical, docsbot.BackupPending, ""),
		batchDoc("Выписка", docsbot.CatMedical, docsbot.BackupFailed, docsbot.BackupReasonQuota),
	}, nil)

	require.Equal(t, fmt.Sprintf(textStatusProgress, cloudGoogleAcc, 2, 4)+"\n▰▰▰▱▱▱▱\n\n"+
		googleQuotaHint()+"\n\n"+
		"📁 Медицина · 4\n• ✅ Анализ крови\n• ⏳ Снимок\n• ⏳ Рецепт\n• ⚠️ Выписка — нет места на Google Диске", text)
}

// A redraw after the retry must not keep the stale retry button: the
// requeued documents are pending again, so the keyboard comes back nil, which
// the send paths turn into an explicit "clear keyboard".
func TestRenderStatusMessage_afterRetryNoStaleButton(t *testing.T) {
	_, kb := renderGoogleStatus(batchMsg, []docsbot.Document{
		batchDoc("a", docsbot.CatWork, docsbot.BackupPending, ""),
		batchDoc("b", docsbot.CatWork, docsbot.BackupBackedUp, ""),
	}, nil)
	require.Nil(t, kb)
}

func TestRenderStatusMessage_manyLinesAreCut(t *testing.T) {
	tests := []struct {
		n    int
		more string // last line, "" when everything is shown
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
				lines = append(lines, batchDoc(fmt.Sprintf("n%d", i), docsbot.CatWork, docsbot.BackupBackedUp, ""))
			}

			text, _ := renderGoogleStatus(batchMsg, lines, nil)

			block := strings.Split(strings.SplitN(text, "\n\n", 2)[1], "\n")
			require.Equal(t, fmt.Sprintf("📁 Работа · %d", tt.n), block[0])
			require.Equal(t, "• ✅ n10", block[min(tt.n, 10)])
			if tt.more == "" {
				require.Len(t, block, 1+tt.n)
				return
			}
			require.Len(t, block, 12, "header, ten lines and the rest")
			require.Equal(t, tt.more, block[11])
			require.NotContains(t, text, "n11")
		})
	}
}

func TestRenderStatusMessage_escapesAndTruncatesTitles(t *testing.T) {
	long := strings.Repeat("я", 100)
	text, _ := renderGoogleStatus(batchMsg, []docsbot.Document{
		batchDoc(`<b>x</b> & "q"`, docsbot.CatWork, docsbot.BackupBackedUp, ""),
		batchDoc(long, docsbot.CatWork, docsbot.BackupBackedUp, ""),
	}, nil)
	require.Contains(t, text, "• ✅ &lt;b&gt;x&lt;/b&gt; &amp; &#34;q&#34;")
	require.NotContains(t, text, "<b>")
	require.NotContains(t, text, long)
	require.Contains(t, text, truncateMiddle(long, listTitleRunes))
}

// A huge batch shrinks the document lists until it fits Telegram's limit, and
// keeps the header, the quota hint and the buttons.
func TestRenderStatusMessage_fitsTelegramLimit(t *testing.T) {
	folders := map[docsbot.Category]string{}
	var lines []docsbot.Document
	for _, cat := range docsbot.AllCategories {
		folders[cat] = strings.Repeat("a", 33)
		for i := 0; i < 40; i++ {
			lines = append(lines, batchDoc(strings.Repeat("<&\"я", 30), cat, docsbot.BackupBackedUp, ""))
		}
	}
	lines = append(lines, batchDoc("bad", docsbot.CatWork, docsbot.BackupFailed, docsbot.BackupReasonQuota))

	text, kb := renderGoogleStatus(batchMsg, lines, folders)

	require.LessOrEqual(t, utf16Len(text), statusTextLimit)
	require.True(t, strings.HasPrefix(text, fmt.Sprintf(textStatusPartial, 440, 441)+"\n"), text[:60])
	require.Contains(t, text, googleQuotaHint())
	require.Contains(t, text, "и ещё")
	require.NotNil(t, kb)
	require.Equal(t, [][]string{{"🔁 Повторить (1)", btnMyDocs}}, buttonTexts(kb.InlineKeyboard))
}

func TestRenderStatusMessage_emptyDoesNotPanic(t *testing.T) {
	text, kb := renderGoogleStatus(batchMsg, nil, nil)
	require.Equal(t, fmt.Sprintf(textStatusProgress, cloudGoogleAcc, 0, 0)+"\n▱▱▱▱▱▱▱", text)
	require.Nil(t, kb)
}

func buttonTexts(rows [][]models.InlineKeyboardButton) [][]string {
	out := make([][]string, len(rows))
	for i, r := range rows {
		for _, b := range r {
			out[i] = append(out[i], b.Text)
		}
	}
	return out
}

func TestRenderStatusMessage_historicalCopiesAndTelegramOnly(t *testing.T) {
	own := batchDoc("own", docsbot.CatWork, docsbot.BackupBackedUp, "")
	old := batchDoc("old", docsbot.CatWork, docsbot.BackupBackedUp, "")
	old.BackupAccount = "b"
	legacy := batchDoc("legacy", docsbot.CatWork, docsbot.BackupBackedUp, "")
	legacy.BackupAccount = ""
	local := batchDoc("local", docsbot.CatWork, docsbot.BackupNone, "")
	text, _ := renderStatusMessage(docsbot.StatusView{
		Message: batchMsg, Chosen: docsbot.ProviderGoogle, Account: "a",
		Lines: []docsbot.Document{own, old, legacy, local},
	}, "")
	require.Contains(t, text, "Загрузил 1 из 4")
	require.Contains(t, text, "old — копия в другом аккаунте")
	require.Contains(t, text, "legacy — аккаунт копии не проверен")
	require.Contains(t, text, "local — только в Telegram")
}

func TestRenderStatusMessage_fourIndependentCopies(t *testing.T) {
	lines := make([]docsbot.Document, 4)
	for i := range lines {
		lines[i] = docsbot.Document{ID: docsbot.DocumentID(fmt.Sprint(i)), Title: "Фото", Category: docsbot.CatWork, BackupStatus: docsbot.BackupFailed, BackupReason: docsbot.BackupReasonIndependent, RemoteID: "app:/Работа/photo.jpg", BackupProvider: docsbot.ProviderYandex, BackupAccount: "a"}
	}
	text, keyboard := renderStatusMessage(docsbot.StatusView{Message: batchMsg, Lines: lines, Chosen: docsbot.ProviderYandex, Account: "a"}, "Most Files")
	require.Contains(t, text, "✅ Загрузил 4 из 4")
	require.Equal(t, 4, strings.Count(text, "• ✅ Фото"))
	require.NotContains(t, text, "отдельная копия")
	require.Equal(t, [][]string{{btnMyDocs}}, buttonTexts(keyboard.InlineKeyboard))
}
