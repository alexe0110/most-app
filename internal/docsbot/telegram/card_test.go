package telegram

import (
	"cmp"
	"fmt"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
)

func TestCardText(t *testing.T) {
	created := time.Date(2026, 3, 5, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name    string
		doc     docsbot.Document
		want    []string
		notWant []string
	}{
		{
			"drive with size and type",
			docsbot.Document{Title: "a", MIME: "application/pdf", FileSize: 204 * 1024, CreatedAt: created,
				BackupStatus: docsbot.BackupBackedUp, RemoteID: "f"},
			[]string{"📄 <b>a</b>\n", "🗂 Другое · PDF · 204\u00a0КБ\n", "📅 Сохранён 05.03.2026\n", "☁️ Google Диск · копия в Telegram"}, []string{"📥"},
		},
		{
			"telegram only, no size and type",
			docsbot.Document{Title: "a", CreatedAt: created},
			[]string{"🗂 Другое\n", "📅 Сохранён 05.03.2026\n", "📥 Только в Telegram"}, []string{" · ", "стр."},
		},
		{
			"pdf with pages",
			docsbot.Document{Title: "ВНЖ", Category: docsbot.CatPassport, MIME: "application/pdf", FileSize: 194 * 1024, PageCount: 3,
				CreatedAt: time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC), BackupStatus: docsbot.BackupBackedUp, SyncStatus: docsbot.SyncOK},
			[]string{"📄 <b>ВНЖ</b>\n🗂 Паспорт и ID · PDF · 3\u00a0стр. · 194\u00a0КБ\n📅 Сохранён 10.11.2026\n☁️ Google Диск · копия в Telegram"}, nil,
		},
		{
			"photo has the image icon",
			docsbot.Document{Title: "Фото", Kind: docsbot.KindPhoto, FileSize: 2 * 1024 * 1024, CreatedAt: created},
			[]string{"🖼 <b>Фото</b>\n", "🗂 Другое · Фото · 2,0\u00a0МБ\n"}, []string{"стр."},
		},
		{
			"image with pixel size",
			docsbot.Document{Title: "Скан", MIME: "image/jpeg", Kind: docsbot.KindDocument, Width: 1280, Height: 960, FileSize: 194 * 1024, CreatedAt: created},
			[]string{"🗂 Другое · JPG · 1280×960 · 194\u00a0КБ\n"}, []string{"стр."},
		},
		{
			"half-known size is left out",
			docsbot.Document{Title: "Скан", MIME: "image/jpeg", Width: 1280, CreatedAt: created},
			[]string{"🗂 Другое · JPG\n"}, []string{"1280"},
		},
		{
			"unknown pages are left out",
			docsbot.Document{Title: "Договор", MIME: "application/pdf", CreatedAt: created},
			[]string{"🗂 Другое · PDF\n"}, []string{"стр."},
		},
		{
			"retired category reads Другое",
			docsbot.Document{Title: "x", Category: "contracts", CreatedAt: created},
			[]string{"🗂 Другое\n"}, nil,
		},
		{
			"file deleted in drive",
			docsbot.Document{Title: "x", CreatedAt: created, BackupStatus: docsbot.BackupBackedUp, SyncStatus: docsbot.SyncMissing},
			[]string{fmt.Sprintf(textStorageMissing, cloudGoogleLoc)}, nil,
		},
		{
			"sync failed keeps its line",
			docsbot.Document{Title: "x", CreatedAt: created, BackupStatus: docsbot.BackupBackedUp, SyncStatus: docsbot.SyncFailed},
			[]string{"⚠️ Не удалось обновить на Google Диске"}, nil,
		},
		{
			"title is escaped",
			docsbot.Document{Title: "<b>x</b> & <script>", CreatedAt: created},
			[]string{"📄 <b>&lt;b&gt;x&lt;/b&gt; &amp; &lt;script&gt;</b>\n"}, []string{"<script>", "<b>x</b>"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := cardText(docsbot.Card{Doc: tt.doc, Chosen: docsbot.ProviderGoogle})
			for _, w := range tt.want {
				require.Contains(t, got, w)
			}
			for _, w := range tt.notWant {
				require.NotContains(t, got, w)
			}
		})
	}
}

func TestFileType(t *testing.T) {
	tests := []struct {
		name string
		doc  docsbot.Document
		want string
	}{
		{"pdf", docsbot.Document{MIME: "application/pdf"}, "PDF"},
		{"jpeg", docsbot.Document{MIME: "image/jpeg"}, "JPG"},
		{"jpg", docsbot.Document{MIME: "image/jpg"}, "JPG"},
		{"png", docsbot.Document{MIME: "image/png"}, "PNG"},
		{"docx by mime", docsbot.Document{MIME: "application/vnd.openxmlformats-officedocument.wordprocessingml.document"}, "DOCX"},
		{"xlsx by mime", docsbot.Document{MIME: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"}, "XLSX"},
		{"webp", docsbot.Document{MIME: "image/webp"}, "WEBP"},
		{"heic", docsbot.Document{MIME: "image/heic"}, "HEIC"},
		{"mime parameters and case", docsbot.Document{MIME: "Application/PDF; charset=binary"}, "PDF"},
		{"the title is not consulted", docsbot.Document{Title: "паспорт.docx", Kind: docsbot.KindDocument}, ""},
		{"unknown mime on a document", docsbot.Document{MIME: "application/x-weird", Kind: docsbot.KindDocument}, ""},
		{"photo", docsbot.Document{Kind: docsbot.KindPhoto, Title: "Паспорт"}, "Фото"},
		{"unknown", docsbot.Document{Kind: docsbot.KindDocument, Title: "Паспорт"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, fileType(tt.doc))
		})
	}
}

func TestHumanSize(t *testing.T) {
	tests := []struct {
		n    int64
		want string
	}{
		{0, ""}, {-5, ""}, {1, "1\u00a0КБ"}, {204 * 1024, "204\u00a0КБ"}, {1363149, "1,3\u00a0МБ"},
	}
	for _, tt := range tests {
		require.Equal(t, tt.want, humanSize(tt.n), "n=%d", tt.n)
	}
}

func TestCardKeyboard_backButton(t *testing.T) {
	doc := docsbot.Document{ID: "1"}
	require.Len(t, cardKeyboard(googleCard(doc, ""), "", "").InlineKeyboard, 4)
	rows := cardKeyboard(googleCard(doc, ""), "s", "").InlineKeyboard
	require.Len(t, rows, 5)
	require.Equal(t, btnBack, rows[4][0].Text)
	require.Equal(t, "d:sb", rows[4][0].CallbackData)
	rows = cardKeyboard(googleCard(doc, ""), "u", "").InlineKeyboard
	require.Equal(t, "d:rmu", rows[4][0].CallbackData, "back to the upcoming expiries")
}

func TestCardKeyboard_folderButton(t *testing.T) {
	doc := docsbot.Document{ID: "1", BackupStatus: docsbot.BackupBackedUp, RemoteID: "f1"}
	tests := []struct {
		name     string
		folderID string
		want     bool
	}{
		{"with folder", "fld", true},
		{"without folder", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var found bool
			for _, row := range cardKeyboard(googleCard(doc, tt.folderID), "", "").InlineKeyboard {
				for _, btn := range row {
					if btn.Text == googleFolderBtn() {
						found = true
						require.Equal(t, "https://drive.google.com/drive/folders/fld", btn.URL)
					}
				}
			}
			require.Equal(t, tt.want, found)
		})
	}
}

func TestFolderURL(t *testing.T) {
	require.Equal(t, "https://drive.google.com/drive/folders/abc_-1", folderURL(docsbot.ProviderGoogle, "abc_-1"))
}

func TestCardKeyboard_folderWithoutDrive(t *testing.T) {
	doc := docsbot.Document{ID: "1"}
	kb := cardKeyboard(googleCard(doc, ""), "", "")
	for _, row := range kb.InlineKeyboard {
		for _, btn := range row {
			require.NotEqual(t, googleFolderBtn(), btn.Text)
		}
	}
	require.Equal(t, googleFolderBtn(), cardKeyboard(googleCard(doc, "fld"), "", "").InlineKeyboard[1][0].Text) // its own row
}

func TestStorageLine(t *testing.T) {
	tests := []struct {
		st       docsbot.BackupStatus
		uploaded docsbot.Provider // the document's own cloud
		chosen   docsbot.Provider
		want     string
		other    bool               // the copy is in another account of the chosen cloud
		sync     docsbot.SyncStatus // "" is ok
	}{
		{docsbot.BackupPending, "", docsbot.ProviderGoogle, "⏳ Загружаю на Google Диск…", false, ""},
		{docsbot.BackupUploading, "", docsbot.ProviderGoogle, "⏳ Загружаю на Google Диск…", false, ""},
		{docsbot.BackupBackedUp, "", docsbot.ProviderGoogle, "☁️ Google Диск · копия в Telegram", false, ""},
		{docsbot.BackupFailed, "", docsbot.ProviderGoogle, "⚠️ Не удалось загрузить на Google Диск", false, ""},
		{docsbot.BackupTooLarge, "", docsbot.ProviderGoogle, "📥 Только в Telegram: больше 20\u00a0МБ", false, ""},
		{docsbot.BackupNone, "", docsbot.ProviderGoogle, "📥 Только в Telegram", false, ""},
		{docsbot.BackupPending, "", docsbot.ProviderYandex, "⏳ Загружаю на Яндекс Диск…", false, ""},
		{docsbot.BackupFailed, "", docsbot.ProviderYandex, "⚠️ Не удалось загрузить на Яндекс Диск", false, ""},
		{docsbot.BackupBackedUp, docsbot.ProviderYandex, docsbot.ProviderYandex, "☁️ Яндекс Диск · копия в Telegram", false, ""},
		{docsbot.BackupBackedUp, docsbot.ProviderYandex, docsbot.ProviderGoogle, "☁️ Яндекс Диск · копия в Telegram", false, ""},
		{docsbot.BackupBackedUp, docsbot.ProviderGoogle, docsbot.ProviderYandex, "☁️ Google Диск · копия в Telegram", false, ""},
		{docsbot.BackupFailed, "", "", "⚠️ Не удалось загрузить в облако", false, ""},
		{st: docsbot.BackupBackedUp, uploaded: docsbot.ProviderGoogle, chosen: docsbot.ProviderGoogle, other: true,
			want: "⛅ Google Диск, другой аккаунт · копия в Telegram"},
		{st: docsbot.BackupBackedUp, uploaded: docsbot.ProviderGoogle, chosen: docsbot.ProviderGoogle, other: true, sync: docsbot.SyncFailed,
			want: "⛅ Google Диск, другой аккаунт · копия в Telegram"},
		{st: docsbot.BackupBackedUp, uploaded: docsbot.ProviderYandex, chosen: docsbot.ProviderYandex, other: true, sync: docsbot.SyncPending,
			want: "⛅ Яндекс Диск, другой аккаунт · копия в Telegram"},
		{st: docsbot.BackupBackedUp, uploaded: docsbot.ProviderGoogle, chosen: docsbot.ProviderGoogle, other: true, sync: docsbot.SyncMissing,
			want: "📥 Файла нет на Google Диске, копия осталась в Telegram"},
	}
	for _, tt := range tests {
		doc := docsbot.Document{BackupStatus: tt.st, BackupProvider: tt.uploaded, SyncStatus: cmp.Or(tt.sync, docsbot.SyncOK)}
		require.Equal(t, tt.want, storageLine(doc, tt.chosen, tt.other), "%s in %q, chosen %q, other account %v", tt.st, tt.uploaded, tt.chosen, tt.other)
	}
}

func TestStorageLine_fileDeletedInDrive(t *testing.T) {
	doc := docsbot.Document{BackupStatus: docsbot.BackupBackedUp, SyncStatus: docsbot.SyncMissing, BackupProvider: docsbot.ProviderYandex}
	require.Equal(t, "📥 Файла нет на Яндекс Диске, копия осталась в Telegram", storageLine(doc, docsbot.ProviderGoogle, false))
}

func TestHumanSize_boundaries(t *testing.T) {
	tests := []struct {
		n    int64
		want string
	}{
		{1024, "1\u00a0КБ"}, {1025, "2\u00a0КБ"}, {1<<20 - 1024, "1023\u00a0КБ"}, {1 << 20, "1,0\u00a0МБ"}, {5 << 20, "5,0\u00a0МБ"},
	}
	for _, tt := range tests {
		require.Equal(t, tt.want, humanSize(tt.n), "n=%d", tt.n)
	}
	// Just below 1 MiB must not render as the impossible "1024\u00a0КБ".
	require.NotEqual(t, "1024\u00a0КБ", humanSize(1<<20-1))
}

// A default title "Категория — 08.11.2026" has a dotted date; it must not be read as
// a file extension.
func TestFileType_defaultAndDottedTitles(t *testing.T) {
	tests := []struct {
		name string
		doc  docsbot.Document
		want string
	}{
		{"default title on a photo", docsbot.Document{Kind: docsbot.KindPhoto, Title: "Медицина — 08.11.2026"}, "Фото"},
		{"default title on a document", docsbot.Document{Kind: docsbot.KindDocument, Title: "Медицина — 08.11.2026"}, ""},
		{"sentence with a dot", docsbot.Document{Kind: docsbot.KindDocument, Title: "Справка. Итоги года"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, fileType(tt.doc))
		})
	}
}

func TestCardKeyboard_noBackWithoutOrigin(t *testing.T) {
	kb := cardKeyboard(googleCard(docsbot.Document{ID: "1"}, ""), "", "")
	require.Len(t, kb.InlineKeyboard, 4)
	require.Contains(t, kb.InlineKeyboard[1][0].Text, "Название")
}

func TestCardKeyboard_backedUpWithoutFolder(t *testing.T) {
	doc := docsbot.Document{ID: "d", BackupStatus: docsbot.BackupBackedUp, RemoteID: "file-1", BackupProvider: docsbot.ProviderGoogle}
	var urls []string
	for _, btn := range cardKeyboard(googleCard(doc, ""), "", "").InlineKeyboard[0] {
		urls = append(urls, btn.URL)
	}
	require.Contains(t, urls, fileURL(docsbot.ProviderGoogle, "file-1"))
	for _, u := range urls {
		require.NotContains(t, u, "/folders/")
	}
}

func TestCardKeyboard_atMostTwoButtonsPerRow(t *testing.T) {
	tests := []struct {
		name     string
		doc      docsbot.Document
		folderID string
		orig     string
	}{
		{"plain", docsbot.Document{ID: "1"}, "", ""},
		{"in drive with folder", docsbot.Document{ID: "1", BackupStatus: docsbot.BackupBackedUp, RemoteID: "f"}, "fld", ""},
		{"convertible with back", docsbot.Document{ID: "1", Kind: docsbot.KindPhoto}, "", "s"},
		{"everything", docsbot.Document{ID: "1", Kind: docsbot.KindPhoto, BackupStatus: docsbot.BackupBackedUp, RemoteID: "f"}, "fld", "l:auto:1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, row := range cardKeyboard(googleCard(tt.doc, tt.folderID), tt.orig, "").InlineKeyboard {
				require.LessOrEqual(t, len(row), 2)
			}
		})
	}
}

func TestCardKeyboard_revokedSyncOffersReconnect(t *testing.T) {
	doc := docsbot.Document{
		ID: "1", BackupStatus: docsbot.BackupBackedUp, RemoteID: "f",
		SyncStatus: docsbot.SyncFailed, SyncReason: docsbot.SyncReasonRevoked,
	}
	buttons := func(kb *models.InlineKeyboardMarkup) (texts []string, urls []string) {
		for _, row := range kb.InlineKeyboard {
			for _, b := range row {
				texts = append(texts, b.Text)
				urls = append(urls, b.URL)
			}
		}
		return texts, urls
	}

	texts, urls := buttons(cardKeyboardWith(googleCard(doc, ""), "", "https://consent", ""))
	require.Contains(t, texts, btnReconnect)
	require.Contains(t, urls, "https://consent")
	require.NotContains(t, texts, btnRetryBackup)

	texts, _ = buttons(cardKeyboardWith(googleCard(doc, ""), "", "", ""))
	require.NotContains(t, texts, btnReconnect, "no link, no button")
	require.NotContains(t, texts, btnRetryBackup, "retrying cannot help")

	doc.SyncReason = ""
	texts, _ = buttons(cardKeyboardWith(googleCard(doc, ""), "", "https://consent", ""))
	require.Contains(t, texts, btnRetryBackup, "an ordinary failure is retried")
	require.NotContains(t, texts, btnReconnect)
}

func TestCardKeyboard_layout(t *testing.T) {
	drive := docsbot.Document{ID: "d1", BackupStatus: docsbot.BackupBackedUp, RemoteID: "f1", BackupProvider: docsbot.ProviderGoogle,
		SyncStatus: docsbot.SyncOK, MIME: "application/pdf", Kind: docsbot.KindDocument}
	with := func(mod func(*docsbot.Document)) docsbot.Document { d := drive; mod(&d); return d }
	tests := []struct {
		name   string
		doc    docsbot.Document
		folder string
		orig   string
		want   [][]string       // button labels per row
		chosen docsbot.Provider // "" keeps Google
		other  bool             // the copy is in another account of the chosen cloud
	}{
		{"telegram only, not convertible",
			docsbot.Document{ID: "d1", MIME: "text/plain"}, "", "",
			[][]string{{btnCardSend}, {btnRename, btnChangeCat}, {btnReminderAdd}, {btnDelete}}, "", false},
		{"in drive, convertible, with folder and back",
			drive, "fld", "s",
			[][]string{{btnCardSend, btnCardOpen}, {googleFolderBtn()}, {btnRename, btnChangeCat}, {btnReminderAdd}, {btnConvertCard, btnDelete}, {btnBack}}, "", false},
		{"sync failed",
			with(func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncFailed }), "", "",
			[][]string{{btnCardSend, btnCardOpen}, {btnRetryBackup}, {btnRename, btnChangeCat}, {btnReminderAdd}, {btnConvertCard, btnDelete}}, "", false},
		{"file deleted in drive",
			with(func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncMissing }), "", "",
			[][]string{{btnCardSend}, {btnReupload}, {btnRename, btnChangeCat}, {btnReminderAdd}, {btnConvertCard, btnDelete}}, "", false},
		{"revoked without link has no retry",
			with(func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncFailed; d.SyncReason = docsbot.SyncReasonRevoked }), "", "l:auto:2",
			[][]string{{btnCardSend, btnCardOpen}, {btnRename, btnChangeCat}, {btnReminderAdd}, {btnConvertCard, btnDelete}, {btnBack}}, "", false},
		{"in yandex: no links to open",
			with(func(d *docsbot.Document) { d.BackupProvider = docsbot.ProviderYandex }), "fld", "",
			[][]string{{btnCardSend}, {btnRename, btnChangeCat}, {btnReminderAdd}, {btnConvertCard, btnDelete}}, docsbot.ProviderYandex, false},
		{"google file after switching to yandex keeps its link",
			drive, "fld", "",
			[][]string{{btnCardSend, btnCardOpen}, {btnRename, btnChangeCat}, {btnReminderAdd}, {btnConvertCard, btnDelete}}, docsbot.ProviderYandex, false},
		{"yandex file while google is chosen: the google folder only",
			with(func(d *docsbot.Document) { d.BackupProvider = docsbot.ProviderYandex }), "fld", "",
			[][]string{{btnCardSend}, {googleFolderBtn()}, {btnRename, btnChangeCat}, {btnReminderAdd}, {btnConvertCard, btnDelete}}, "", false},
		{"another account's failed sync offers no retry",
			with(func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncFailed }), "", "",
			[][]string{{btnCardSend, btnCardOpen}, {btnRename, btnChangeCat}, {btnReminderAdd}, {btnConvertCard, btnDelete}}, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got [][]string
			card := googleCard(tt.doc, tt.folder)
			if tt.chosen != "" {
				card.Chosen = tt.chosen
			}
			card.OtherAccount = tt.other
			for _, row := range cardKeyboard(card, tt.orig, "").InlineKeyboard {
				require.LessOrEqual(t, len(row), 2, "at most two buttons per row")
				var labels []string
				for _, btn := range row {
					if len(row) == 2 {
						require.LessOrEqual(t, len([]rune(btn.Text)), 16, "short label in a shared row: %q", btn.Text)
					}
					labels = append(labels, btn.Text)
				}
				got = append(got, labels)
			}
			require.Equal(t, tt.want, got)
		})
	}
}

// googleCard is the card of doc for a user whose chosen cloud is Google Drive.
func googleCard(doc docsbot.Document, folderID string) docsbot.Card {
	return docsbot.Card{Doc: doc, CategoryFolderID: folderID, Chosen: docsbot.ProviderGoogle}
}

// googleFolderBtn is the folder button of a card in Google Drive.
func googleFolderBtn() string { return fmt.Sprintf(btnOpenFolder, cloudGoogleLoc) }

// Expected Yandex Disk links, written out: «Приложения/Most Files/<folder>».
const (
	yandexAppURL      = "https://disk.yandex.ru/client/disk/%D0%9F%D1%80%D0%B8%D0%BB%D0%BE%D0%B6%D0%B5%D0%BD%D0%B8%D1%8F/Most%20Files/"
	yandexPassportURL = yandexAppURL + "%D0%9F%D0%B0%D1%81%D0%BF%D0%BE%D1%80%D1%82%20%D0%B8%20ID" // «Паспорт и ID»
	yandexAutoURL     = yandexAppURL + "%D0%90%D0%B2%D1%82%D0%BE"                                 // «Авто»
	yandexOtherURL    = yandexAppURL + "%D0%94%D1%80%D1%83%D0%B3%D0%BE%D0%B5"                     // «Другое»
)

func TestYandexFolderURL(t *testing.T) {
	tests := []struct {
		name      string
		appFolder string
		remoteID  string
		want      string
	}{
		{"cyrillic folder", "Most Files", "app:/Авто/a.pdf", yandexAutoURL},
		{"spaces and cyrillic in the folder", "Most Files", "app:/Паспорт и ID/a.pdf", yandexPassportURL},
		{"nested folder, segment by segment", "Most Files", "app:/Авто/2026/a.pdf", yandexAutoURL + "/2026"},
		{"reserved characters are escaped", "Most Files", "app:/A?B#C/a.pdf", yandexAppURL + "A%3FB%23C"},
		{"file at the app root", "Most Files", "app:/a.pdf", ""},
		{"malformed remote id", "Most Files", "r1", ""},
		{"yandex not configured", "", "app:/Авто/a.pdf", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, yandexFolderURL(tt.appFolder, tt.remoteID))
		})
	}
}

func TestCard_yandexManualRecovery(t *testing.T) {
	for _, tt := range []struct {
		reason docsbot.BackupReason
		text   string
	}{
		{docsbot.BackupReasonIndependent, "☁️ Загружен на Яндекс Диск · копия в Telegram"},
		{docsbot.BackupReasonManual, "Связанную копию на Яндекс Диске подтвердить не удалось"},
	} {
		doc := docsbot.Document{ID: "copy-id", Title: "Документ", BackupStatus: docsbot.BackupFailed, BackupReason: tt.reason}
		require.Contains(t, cardText(docsbot.Card{Doc: doc, Chosen: docsbot.ProviderYandex}), tt.text)
		require.Contains(t, cardText(docsbot.Card{Doc: doc, Chosen: docsbot.ProviderYandex}), "copy-id")
		kb := cardKeyboard(docsbot.Card{Doc: doc, Chosen: docsbot.ProviderYandex}, "", "Most")
		require.Len(t, kb.InlineKeyboard[0], 2)
		require.Contains(t, kb.InlineKeyboard[0][1].URL, "disk.yandex.ru/client/disk")
	}
	doc := docsbot.Document{ID: "saved", BackupStatus: docsbot.BackupBackedUp, SyncStatus: docsbot.SyncFailed,
		SyncReason: docsbot.SyncReasonManual, BackupProvider: docsbot.ProviderYandex, RemoteID: "app:/old/file.pdf"}
	require.Contains(t, cardText(docsbot.Card{Doc: doc, Chosen: docsbot.ProviderYandex}), "Файл на Яндекс Диске не менял")
	for _, row := range cardKeyboard(docsbot.Card{Doc: doc, Chosen: docsbot.ProviderYandex}, "", "Most").InlineKeyboard {
		for _, btn := range row {
			require.NotEqual(t, btnRetryBackup, btn.Text)
		}
	}
}

func TestCardKeyboard_yandexOpenFolder(t *testing.T) {
	tests := []struct {
		name         string
		mod          func(*docsbot.Document) // changes to a backed-up Yandex passport document
		googleChosen bool                    // false: Yandex is the chosen cloud
		oldFolder    bool                    // Card.FileInOldFolder
		noFolder     bool                    // Yandex not configured: no app folder
		wantText     string                  // "" means no button in the top row
		wantURL      string
	}{
		{name: "yandex document", wantText: btnCardOpenFolder, wantURL: yandexPassportURL},
		{name: "chosen cloud is google", googleChosen: true, wantText: btnCardOpenFolder, wantURL: yandexPassportURL},
		{name: "sync pending after category change: the folder the file is in",
			mod:      func(d *docsbot.Document) { d.Category, d.SyncStatus = docsbot.CatAuto, docsbot.SyncPending },
			wantText: btnCardOpenFolder, wantURL: yandexPassportURL},
		{name: "sync failed still links", mod: func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncFailed },
			wantText: btnCardOpenFolder, wantURL: yandexPassportURL},
		{name: "file left in the old folder", mod: func(d *docsbot.Document) { d.Category = docsbot.CatAuto }, oldFolder: true,
			wantText: btnCardOpenFolder, wantURL: yandexPassportURL},
		{name: "file moved to the new folder",
			mod:      func(d *docsbot.Document) { d.Category, d.RemoteID = docsbot.CatAuto, "app:/Авто/a.pdf" },
			wantText: btnCardOpenFolder, wantURL: yandexAutoURL},
		{name: "retired category: the folder in the remote id",
			mod:      func(d *docsbot.Document) { d.Category, d.RemoteID = "retired", "app:/Другое/a.pdf" },
			wantText: btnCardOpenFolder, wantURL: yandexOtherURL},
		{name: "file missing", mod: func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncMissing }},
		{name: "yandex not configured", noFolder: true},
		{name: "not uploaded", mod: func(d *docsbot.Document) { d.BackupStatus = docsbot.BackupPending }},
		{name: "malformed remote id", mod: func(d *docsbot.Document) { d.RemoteID = "r1" }},
		{name: "google document keeps its file link",
			mod:      func(d *docsbot.Document) { d.BackupProvider, d.RemoteID = docsbot.ProviderGoogle, "r1" },
			wantText: btnCardOpen, wantURL: "https://drive.google.com/file/d/r1/view"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := docsbot.Document{ID: "d1", Category: docsbot.CatPassport, BackupStatus: docsbot.BackupBackedUp,
				RemoteID: "app:/Паспорт и ID/a.pdf", BackupProvider: docsbot.ProviderYandex, SyncStatus: docsbot.SyncOK,
				MIME: "application/pdf", Kind: docsbot.KindDocument}
			if tt.mod != nil {
				tt.mod(&doc)
			}
			card := docsbot.Card{Doc: doc, Chosen: docsbot.ProviderYandex, FileInOldFolder: tt.oldFolder}
			if tt.googleChosen {
				card.Chosen = docsbot.ProviderGoogle
			}
			folder := "Most Files"
			if tt.noFolder {
				folder = ""
			}
			kb := cardKeyboard(card, "s", folder)
			for _, row := range kb.InlineKeyboard {
				require.LessOrEqual(t, len(row), 2, "at most two buttons per row")
			}
			top := kb.InlineKeyboard[0]
			require.Equal(t, btnCardSend, top[0].Text)
			if tt.wantText == "" {
				require.Len(t, top, 1)
				return
			}
			require.Len(t, top, 2)
			require.Equal(t, tt.wantText, top[1].Text)
			require.Equal(t, tt.wantURL, top[1].URL)
			require.Empty(t, top[1].CallbackData)
		})
	}
}
