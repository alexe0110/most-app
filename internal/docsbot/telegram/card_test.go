package telegram

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/emoji"
)

// glyphs is a screen's text with ordinary emoji in place of the custom ones.
func glyphs(text string) string {
	plain, _ := emoji.PlainForm(text, nil)
	return plain
}

func TestCardText(t *testing.T) {
	almaty, err := time.LoadLocation("Asia/Almaty")
	require.NoError(t, err)
	expiry := func(mod func(*docsbot.Reminder)) *docsbot.Reminder {
		r := &docsbot.Reminder{ExpiresOn: docsbot.Date{Year: 2027, Month: 12, Day: 31}, LeadDays: 7,
			RemindAt: time.Date(2027, 12, 24, 10, 0, 0, 0, almaty)}
		mod(r)
		return r
	}
	long := strings.Repeat("Ж", docsbot.MaxTitleRunes)
	tests := []struct {
		name string
		doc  docsbot.Document
		rem  *docsbot.Reminder
		want string
	}{
		{"in the cloud, with an expiry and a reminder to come",
			docsbot.Document{Title: "Полис для поездки", Category: docsbot.CatInsurance, MIME: "application/pdf", FileSize: 340 * 1024, PageCount: 2,
				BackupStatus: docsbot.BackupBackedUp, BackupProvider: docsbot.ProviderGoogle, RemoteID: "f"},
			expiry(func(r *docsbot.Reminder) { r.Ahead = true }),
			"🛡️ <b>Полис для поездки</b>\nСтраховки · PDF · 2\u00a0стр. · 340\u00a0КБ\n\n" +
				"<blockquote>📅 <b>Действует до 31.12.2027</b>\n🔔 Напомню 24.12.2027 в 10:00 (Алматы)</blockquote>\n\n" +
				"☁️ Telegram · Google Диск"},
		{"a separate copy on Yandex Disk, the title is a UUID, the expiry is over",
			docsbot.Document{Title: "00000000-0000-4000-8000-000000000001", BackupStatus: docsbot.BackupFailed, BackupReason: docsbot.BackupReasonIndependent,
				BackupProvider: docsbot.ProviderYandex, RemoteID: "app:/Копии Most/00000000-0000-4000-8000-000000000002"},
			expiry(func(r *docsbot.Reminder) { r.Expired = true }),
			"📁 <b>00000000-0000-4000-8000-000000000001</b>\nДругое\n\n<blockquote>📅 <b>Срок истёк 31.12.2027</b></blockquote>\n\n☁️ Telegram · Яндекс Диск"},
		{"the reminder is closed: the expiry stays, no bell",
			docsbot.Document{Title: "a"}, expiry(func(r *docsbot.Reminder) { r.SentAt = r.RemindAt }),
			"📁 <b>a</b>\nДругое\n\n<blockquote>📅 <b>Действует до 31.12.2027</b></blockquote>\n\n☁️ Telegram"},
		{"the expiry is over",
			docsbot.Document{Title: "a"}, expiry(func(r *docsbot.Reminder) { r.Expired = true }),
			"📁 <b>a</b>\nДругое\n\n<blockquote>📅 <b>Срок истёк 31.12.2027</b></blockquote>\n\n☁️ Telegram"},
		{"no expiry: no quote, no gap for it",
			docsbot.Document{Title: "ВНЖ", Category: docsbot.CatPassport, MIME: "application/pdf", FileSize: 194 * 1024, PageCount: 3}, nil,
			"🪪 <b>ВНЖ</b>\nПаспорт и ID · PDF · 3\u00a0стр. · 194\u00a0КБ\n\n☁️ Telegram"},
		{"photo", docsbot.Document{Title: "a", Kind: docsbot.KindPhoto, Width: 1280, Height: 960, FileSize: 2 << 20}, nil,
			"📁 <b>a</b>\nДругое · Фото · 1280×960 · 2,0\u00a0МБ\n\n☁️ Telegram"},
		{"image sent as a file", docsbot.Document{Title: "a", MIME: "image/jpeg", Width: 1280, Height: 960}, nil,
			"📁 <b>a</b>\nДругое · JPG · 1280×960\n\n☁️ Telegram"},
		{"half-known pixel size is left out", docsbot.Document{Title: "a", MIME: "image/jpeg", Width: 1280}, nil,
			"📁 <b>a</b>\nДругое · JPG\n\n☁️ Telegram"},
		{"nothing known but the category", docsbot.Document{Title: "a", Category: docsbot.CatInbox}, nil,
			"📥 <b>a</b>\nВходящие\n\n☁️ Telegram"},
		{"retired category reads as other", docsbot.Document{Title: "a", Category: "contracts"}, nil,
			"📁 <b>a</b>\nДругое\n\n☁️ Telegram"},
		{"HTML in the title", docsbot.Document{Title: "<b>x</b> & <script>"}, nil,
			"📁 <b>&lt;b&gt;x&lt;/b&gt; &amp; &lt;script&gt;</b>\nДругое\n\n☁️ Telegram"},
		{"the longest title is complete", docsbot.Document{Title: long}, nil,
			"📁 <b>" + long + "</b>\nДругое\n\n☁️ Telegram"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.doc.CreatedAt = time.Date(2026, 3, 5, 0, 0, 0, 0, time.UTC) // shown by «Ещё», not here
			require.Equal(t, tt.want, glyphs(cardText(docsbot.Card{Doc: tt.doc, Chosen: docsbot.ProviderGoogle, Reminder: tt.rem})))
		})
	}
}

// A list marks a document that needs the user exactly when its card warns about
// the state of the copy. A copy of another or an unknown account is a warning
// of the card alone.
func TestNeedsUser_agreesWithTheCard(t *testing.T) {
	backups := []docsbot.BackupStatus{docsbot.BackupNone, docsbot.BackupPending, docsbot.BackupUploading, docsbot.BackupBackedUp, docsbot.BackupFailed, docsbot.BackupTooLarge}
	reasons := []docsbot.BackupReason{"", docsbot.BackupReasonQuota, docsbot.BackupReasonRevoked, docsbot.BackupReasonUnavailable,
		docsbot.BackupReasonManual, docsbot.BackupReasonUncertain, docsbot.BackupReasonIndependent}
	syncs := []docsbot.SyncStatus{"", docsbot.SyncOK, docsbot.SyncPending, docsbot.SyncFailed, docsbot.SyncMissing}
	syncReasons := []string{"", docsbot.SyncReasonRevoked, docsbot.SyncReasonManual, docsbot.SyncReasonInFlight, docsbot.SyncReasonUncertain}
	marked := map[string]bool{}
	for _, backup := range backups {
		for _, reason := range reasons {
			if reason != "" && backup != docsbot.BackupFailed {
				continue // only a failed upload has a reason
			}
			for _, sync := range syncs {
				for _, syncReason := range syncReasons {
					doc := docsbot.Document{BackupStatus: backup, BackupReason: reason, SyncStatus: sync, SyncReason: syncReason, BackupProvider: docsbot.ProviderYandex}
					state := fmt.Sprintf("%s/%s, %s/%s", backup, reason, sync, syncReason)
					warns := func(card docsbot.Card) bool { return strings.HasPrefix(storageLine(card), emoji.Warn.Tag()) }

					require.Equal(t, warns(docsbot.Card{Doc: doc}), needsUser(doc), state)
					if needsUser(doc) {
						marked[string(backup)+"/"+string(sync)] = true
						require.True(t, warns(docsbot.Card{Doc: doc, OtherAccount: true}), state)
						require.True(t, warns(docsbot.Card{Doc: doc, Unverified: true}), state)
					}
				}
			}
		}
	}
	require.True(t, marked["backed_up/missing"] && marked["backed_up/failed"] && marked["failed/"], "%v", marked)
	require.False(t, marked["backed_up/pending"] || marked["none/"] || marked["too_large/"] || marked["uploading/"], "%v", marked)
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

// Expected Yandex Disk links, written out: «Приложения/Most Files/<folder>».
const (
	yandexAppURL      = "https://disk.yandex.ru/client/disk/%D0%9F%D1%80%D0%B8%D0%BB%D0%BE%D0%B6%D0%B5%D0%BD%D0%B8%D1%8F/Most%20Files/"
	yandexPassportURL = yandexAppURL + "%D0%9F%D0%B0%D1%81%D0%BF%D0%BE%D1%80%D1%82%20%D0%B8%20ID" // «Паспорт и ID»
	yandexAutoURL     = yandexAppURL + "%D0%90%D0%B2%D1%82%D0%BE"                                 // «Авто»
	yandexWorkURL     = yandexAppURL + "%D0%A0%D0%B0%D0%B1%D0%BE%D1%82%D0%B0"                     // «Работа»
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
