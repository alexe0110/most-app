package telegram

import (
	"fmt"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/emoji"
)

// googleCard is the card of doc for a user whose chosen cloud is Google Drive.
func googleCard(doc docsbot.Document, folderID string) docsbot.Card {
	return docsbot.Card{Doc: doc, CategoryFolderID: folderID, Chosen: docsbot.ProviderGoogle}
}

// labels are the button texts per row, as buttonTexts, of a keyboard drawn with
// ordinary emoji.
func labels(kb *models.InlineKeyboardMarkup) [][]string {
	_, plain := emoji.PlainForm("", kb)
	return buttonTexts(plain.InlineKeyboard)
}

// Every state of the copy has a line of its own and at most one action that can
// mend it.
func TestCard_states(t *testing.T) {
	const (
		google, yandex = docsbot.ProviderGoogle, docsbot.ProviderYandex
		send, more     = "📤 Прислать файл", btnCardMore
		openGoogle     = "Google Диск"
		openYandex     = btnCardOpenFolder
	)
	in := func(p docsbot.Provider, sync docsbot.SyncStatus, reason string) docsbot.Document {
		id := "f1"
		if p == yandex {
			id = "app:/Авто/a & b.pdf"
		}
		return docsbot.Document{BackupStatus: docsbot.BackupBackedUp, BackupProvider: p, RemoteID: id, SyncStatus: sync, SyncReason: reason}
	}
	failed := func(reason docsbot.BackupReason, remoteID string) docsbot.Document {
		doc := docsbot.Document{BackupStatus: docsbot.BackupFailed, BackupReason: reason, RemoteID: remoteID}
		if remoteID != "" {
			doc.BackupProvider = yandex
		}
		return doc
	}
	const (
		googleLost = "⚠️ Нет доступа к Google Диску. Файл можно получить в Telegram. Чтобы проверить копию, подключи тот же аккаунт Google."
		yandexLost = "⚠️ Нет доступа к Яндекс Диску. Файл можно получить в Telegram. Чтобы проверить копию, подключи тот же аккаунт Яндекса."
	)
	googleRevoked, yandexRevoked := in(google, docsbot.SyncFailed, docsbot.SyncReasonRevoked), in(yandex, docsbot.SyncFailed, docsbot.SyncReasonRevoked)
	link := func(v *cardView) { v.reconnectURL = "https://consent" }
	tests := []struct {
		name   string
		doc    docsbot.Document
		chosen docsbot.Provider
		mod    func(*cardView)
		want   string
		rows   [][]string
	}{
		{"no cloud", docsbot.Document{BackupStatus: docsbot.BackupNone}, "", nil,
			"☁️ Telegram", [][]string{{send}, {more}}},
		{"too large for a cloud", docsbot.Document{BackupStatus: docsbot.BackupTooLarge}, google, nil,
			"☁️ Telegram. Файлы больше 20\u00a0МБ в облако не загружаю.", [][]string{{send}, {more}}},
		{"queued", docsbot.Document{BackupStatus: docsbot.BackupPending}, google, nil,
			"☁️ Загружаю на Google Диск…", [][]string{{send}, {more}}},
		{"uploading", docsbot.Document{BackupStatus: docsbot.BackupUploading}, yandex, nil,
			"☁️ Загружаю на Яндекс Диск…", [][]string{{send}, {more}}},
		{"in Google", in(google, docsbot.SyncOK, ""), google, nil,
			"☁️ Telegram · Google Диск", [][]string{{send}, {openGoogle, more}}},
		{"in Yandex", in(yandex, docsbot.SyncOK, ""), yandex, nil,
			"☁️ Telegram · Яндекс Диск", [][]string{{send}, {openYandex, more}}},
		{"in Google while Yandex is chosen", in(google, docsbot.SyncOK, ""), yandex, nil,
			"☁️ Telegram · Google Диск", [][]string{{send}, {openGoogle, more}}},
		{"updating", in(google, docsbot.SyncPending, docsbot.SyncReasonInFlight), google, nil,
			"☁️ Обновляю на Google Диске…", [][]string{{send}, {openGoogle, more}}},

		{"upload failed", failed(docsbot.BackupReasonQuota, ""), google, nil,
			"⚠️ Не удалось загрузить на Google Диск. Документ в Telegram на месте.", [][]string{{send}, {btnRetryUpload}, {more}}},
		{"upload failed, on its live status", failed(docsbot.BackupReasonQuota, ""), google, func(v *cardView) { v.status = "sm1" },
			"⚠️ Не удалось загрузить на Google Диск. Документ в Telegram на месте.", [][]string{{send}, {btnRetryUpload}, {more}}},
		{"upload failed, no cloud to repeat it to", failed(docsbot.BackupReasonQuota, ""), "", func(v *cardView) { v.status, v.card.CanUpload = "sm1", false },
			"⚠️ Не удалось загрузить в облако. Документ в Telegram на месте. Чтобы повторить загрузку, проверь облако в /settings.", [][]string{{send}, {more}}},
		{"update failed", in(google, docsbot.SyncFailed, ""), google, nil,
			"⚠️ Не удалось обновить файл на Google Диске. Изменения сохранены в Telegram.", [][]string{{send}, {btnRetrySync}, {openGoogle, more}}},
		{"access lost to Google", googleRevoked, google, link, googleLost, [][]string{{send}, {btnReconnect}, {openGoogle, more}}},
		{"access lost to Google, nothing chosen: the consent is Google's", googleRevoked, "", link, googleLost, [][]string{{send}, {btnReconnect}, {openGoogle, more}}},
		{"access lost to Google, Yandex chosen: the consent is Yandex's", googleRevoked, yandex, link, googleLost, [][]string{{send}, {openGoogle, more}}},
		{"access lost to Yandex", yandexRevoked, yandex, link, yandexLost, [][]string{{send}, {btnReconnect}, {openYandex, more}}},
		{"access lost to Yandex, nothing chosen: the consent is Google's", yandexRevoked, "", link, yandexLost, [][]string{{send}, {openYandex, more}}},
		{"access lost to Yandex, Google chosen: the consent is Google's", yandexRevoked, google, link, yandexLost, [][]string{{send}, {openYandex, more}}},
		{"access lost to Yandex, which is off since: the consent is Google's", yandexRevoked, yandex, func(v *cardView) { link(v); v.yandexFolder = "" },
			yandexLost, [][]string{{send}, {more}}},
		{"access lost, no link to reconnect", yandexRevoked, yandex, nil, yandexLost, [][]string{{send}, {openYandex, more}}},
		{"file gone", in(google, docsbot.SyncMissing, ""), google, nil,
			"⚠️ Файла нет на Google Диске. Документ остался в Telegram.", [][]string{{send}, {btnReupload}, {more}}},
		{"file gone, no cloud to upload it to", in(google, docsbot.SyncMissing, ""), "", func(v *cardView) { v.card.CanUpload = false },
			"⚠️ Файла нет на Google Диске. Документ остался в Telegram. Чтобы повторить загрузку, проверь облако в /settings.", [][]string{{send}, {more}}},
		{"file gone from Google while Yandex is chosen", in(google, docsbot.SyncMissing, ""), yandex, nil,
			"⚠️ Файла нет на Google Диске. Документ остался в Telegram.", [][]string{{send}, {more}}},
		{"file gone from Google, no access to the chosen Yandex", in(google, docsbot.SyncMissing, ""), yandex, func(v *cardView) { v.card.CanUpload = false },
			"⚠️ Файла нет на Google Диске. Документ остался в Telegram.", [][]string{{send}, {more}}},

		{"another account", in(google, docsbot.SyncOK, ""), google, func(v *cardView) { v.card.OtherAccount = true },
			"⚠️ Копия на Google Диске в другом аккаунте, я её не меняю. Документ в Telegram на месте.", [][]string{{send}, {openGoogle, more}}},
		{"another account, update failed: not the bot's to repeat", in(google, docsbot.SyncFailed, ""), google, func(v *cardView) { v.card.OtherAccount = true },
			"⚠️ Копия на Google Диске в другом аккаунте, я её не меняю. Документ в Telegram на месте.", [][]string{{send}, {openGoogle, more}}},
		{"another account, access lost", googleRevoked, google, func(v *cardView) { link(v); v.card.OtherAccount = true },
			"⚠️ Копия на Google Диске в другом аккаунте, я её не меняю. Документ в Telegram на месте.", [][]string{{send}, {openGoogle, more}}},
		{"another account, file gone", in(google, docsbot.SyncMissing, ""), google, func(v *cardView) { v.card.OtherAccount, v.card.CanUpload = true, false },
			"⚠️ Файла нет на Google Диске. Документ остался в Telegram.", [][]string{{send}, {more}}},
		{"account not verified", in(google, docsbot.SyncFailed, ""), google, func(v *cardView) { v.card.Unverified = true },
			"⚠️ Не удалось подтвердить аккаунт копии на Google Диске. Проверь файл вручную. Документ в Telegram на месте.",
			[][]string{{send}, {openGoogle, more}}},
		{"account not verified, in Yandex", in(yandex, docsbot.SyncOK, ""), yandex, func(v *cardView) { v.card.Unverified = true },
			"⚠️ Не удалось подтвердить аккаунт копии на Яндекс Диске. Проверь файл вручную. Документ в Telegram на месте.",
			[][]string{{send}, {btnFindCopy}, {openYandex, more}}},

		{"separate Yandex copy", failed(docsbot.BackupReasonIndependent, "app:/Авто/a & b.pdf"), yandex, nil,
			"☁️ Telegram · Яндекс Диск", [][]string{{send}, {openYandex, more}}},
		{"separate Yandex copy without a recorded path", failed(docsbot.BackupReasonIndependent, ""), yandex, nil,
			"☁️ Telegram · Яндекс Диск", [][]string{{send}, {openYandex, more}}},
		{"separate Yandex copy in another account", failed(docsbot.BackupReasonIndependent, "app:/Авто/a & b.pdf"), yandex, func(v *cardView) { v.card.OtherAccount = true },
			"⚠️ Копия на Яндекс Диске в другом аккаунте, я её не меняю. Документ в Telegram на месте.",
			[][]string{{send}, {openYandex, more}}},
		{"separate Yandex copy, its account not recorded: the card does not ask to check it", failed(docsbot.BackupReasonIndependent, "app:/Авто/a & b.pdf"), yandex, func(v *cardView) { v.card.Unverified = true },
			"☁️ Telegram · Яндекс Диск", [][]string{{send}, {openYandex, more}}},
		{"separate Yandex copy under the document's id", failed(docsbot.BackupReasonIndependent, "app:/Копии Most/00000000-0000-4000-8000-000000000001"), yandex, nil,
			"☁️ Telegram · Яндекс Диск", [][]string{{send}, {openYandex, more}}},
		{"unknown Yandex upload, on its live status", failed(docsbot.BackupReasonManual, "app:/Авто/a & b.pdf"), yandex, func(v *cardView) { v.status = "sm1" },
			"⚠️ Не удалось проверить загрузку. Файл остался в Telegram. Проверь папку на Яндекс Диске. Возможно, копия уже там.",
			[][]string{{send}, {btnFindCopy}, {openYandex, more}}},
		{"unknown Yandex upload without a recorded path", failed(docsbot.BackupReasonManual, ""), yandex, nil,
			"⚠️ Не удалось проверить загрузку. Файл остался в Telegram. Проверь папку на Яндекс Диске. Возможно, копия уже там.",
			[][]string{{send}, {openYandex, more}}},
		{"unknown Yandex upload to another account", failed(docsbot.BackupReasonManual, "app:/Авто/a & b.pdf"), yandex, func(v *cardView) { v.card.OtherAccount = true },
			"⚠️ Не удалось проверить загрузку. Файл остался в Telegram. Проверь папку на Яндекс Диске. Возможно, копия уже там. " +
				"Загружал в другой аккаунт, не в подключённый.",
			[][]string{{send}, {btnFindCopy}, {openYandex, more}}},
		{"unknown upload, its cloud not recorded: not the one chosen since", failed(docsbot.BackupReasonUncertain, ""), yandex, func(v *cardView) { v.status = "sm1" },
			"⚠️ Не удалось проверить загрузку. Файл остался в Telegram. Проверь папку в облаке. Возможно, копия уже там.", [][]string{{send}, {more}}},
		{"unknown Google update", in(google, docsbot.SyncFailed, docsbot.SyncReasonUncertain), google, nil,
			"⚠️ Не удалось проверить изменение файла на Google Диске. В Telegram оно сохранено. Проверь копию вручную.", [][]string{{send}, {openGoogle, more}}},
		{"unknown Yandex update", in(yandex, docsbot.SyncFailed, docsbot.SyncReasonUncertain), yandex, nil,
			"⚠️ Не удалось проверить изменение файла на Яндекс Диске. В Telegram оно сохранено. Проверь копию вручную.",
			[][]string{{send}, {btnFindCopy}, {openYandex, more}}},
		{"manual Yandex update", in(yandex, docsbot.SyncFailed, docsbot.SyncReasonManual), yandex, nil,
			"⚠️ Файл на Яндекс Диске не менял. Проверь копию вручную. Документ в Telegram на месте.", [][]string{{send}, {btnFindCopy}, {openYandex, more}}},
		{"another account, in Yandex", in(yandex, docsbot.SyncOK, ""), yandex, func(v *cardView) { v.card.OtherAccount = true },
			"⚠️ Копия на Яндекс Диске в другом аккаунте, я её не меняю. Документ в Telegram на месте.", [][]string{{send}, {openYandex, more}}},
		{"another account, in Yandex, manual update: the card does not ask to check it", in(yandex, docsbot.SyncFailed, docsbot.SyncReasonManual), yandex, func(v *cardView) { v.card.OtherAccount = true },
			"⚠️ Копия на Яндекс Диске в другом аккаунте, я её не меняю. Документ в Telegram на месте.", [][]string{{send}, {openYandex, more}}},
		{"another account, in Yandex, unknown update: the card does not ask to check it", in(yandex, docsbot.SyncFailed, docsbot.SyncReasonUncertain), yandex, func(v *cardView) { v.card.OtherAccount = true },
			"⚠️ Копия на Яндекс Диске в другом аккаунте, я её не меняю. Документ в Telegram на месте.", [][]string{{send}, {openYandex, more}}},
		{"update failed in Yandex: repeated, not checked by hand", in(yandex, docsbot.SyncFailed, ""), yandex, nil,
			"⚠️ Не удалось обновить файл на Яндекс Диске. Изменения сохранены в Telegram.", [][]string{{send}, {btnRetrySync}, {openYandex, more}}},
		{"file gone from Yandex", in(yandex, docsbot.SyncMissing, ""), yandex, nil,
			"⚠️ Файла нет на Яндекс Диске. Документ остался в Telegram.", [][]string{{send}, {btnReupload}, {more}}},
		{"manual Google update", in(google, docsbot.SyncFailed, docsbot.SyncReasonManual), google, nil,
			"⚠️ Файл на Google Диске не менял. Проверь копию вручную. Документ в Telegram на месте.", [][]string{{send}, {openGoogle, more}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.doc.ID = "d1"
			v := cardView{card: docsbot.Card{Doc: tt.doc, Chosen: tt.chosen, CanUpload: true}, yandexFolder: "Most Files"}
			if tt.mod != nil {
				tt.mod(&v)
			}

			require.Equal(t, tt.want, glyphs(storageLine(v.card)))
			require.Equal(t, tt.rows, labels(v.keyboard()))
		})
	}
}

// The rows keep their order whatever is missing between them.
func TestCardKeyboard_rowOrder(t *testing.T) {
	inbox := docsbot.Document{ID: "d1", Category: docsbot.CatInbox, BackupStatus: docsbot.BackupBackedUp, RemoteID: "f1",
		BackupProvider: docsbot.ProviderGoogle, SyncStatus: docsbot.SyncFailed}
	full := cardView{card: googleCard(inbox, "fld"), orig: "s:2"}
	const folder = "📁 Папка на Google Диске"
	tests := []struct {
		name string
		mod  func(*cardView)
		want [][]string
	}{
		{"everything", func(*cardView) {},
			[][]string{{"📤 Прислать файл"}, {btnRetrySync}, {btnPickCategory}, {"Google Диск", btnCardMore}, {folder}, {btnToList}}},
		{"nothing to mend", func(v *cardView) { v.card.Doc.SyncStatus = docsbot.SyncOK },
			[][]string{{"📤 Прислать файл"}, {btnPickCategory}, {"Google Диск", btnCardMore}, {folder}, {btnToList}}},
		{"sorted out", func(v *cardView) { v.card.Doc.Category = docsbot.CatAuto },
			[][]string{{"📤 Прислать файл"}, {btnRetrySync}, {"Google Диск", btnCardMore}, {folder}, {btnToList}}},
		{"a copy to check by hand", func(v *cardView) {
			v.card.Doc.BackupProvider, v.card.Doc.RemoteID, v.card.Doc.SyncReason = docsbot.ProviderYandex, "app:/Авто/a.pdf", docsbot.SyncReasonUncertain
		}, [][]string{{"📤 Прислать файл"}, {btnFindCopy}, {btnPickCategory}, {btnCardMore}, {folder}, {btnToList}}},
		{"no copy, no link", func(v *cardView) { v.card.Doc.BackupStatus = docsbot.BackupNone },
			[][]string{{"📤 Прислать файл"}, {btnPickCategory}, {btnCardMore}, {folder}, {btnToList}}},
		{"no folder yet", func(v *cardView) { v.card.CategoryFolderID = "" },
			[][]string{{"📤 Прислать файл"}, {btnRetrySync}, {btnPickCategory}, {"Google Диск", btnCardMore}, {btnToList}}},
		{"no folder links in Yandex", func(v *cardView) { v.card.Chosen = docsbot.ProviderYandex },
			[][]string{{"📤 Прислать файл"}, {btnRetrySync}, {btnPickCategory}, {"Google Диск", btnCardMore}, {btnToList}}},
		{"opened from nowhere", func(v *cardView) { v.orig = "" },
			[][]string{{"📤 Прислать файл"}, {btnRetrySync}, {btnPickCategory}, {"Google Диск", btnCardMore}, {folder}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := full
			tt.mod(&v)
			require.Equal(t, tt.want, labels(v.keyboard()))
		})
	}

	rows := full.keyboard().InlineKeyboard
	require.Equal(t, stylePrimary, rows[0][0].Style)
	require.Equal(t, []string{"d:snd:d1", "d:rs:d1", "d:chc:d1", "", "d:m:d1", "", "d:sb:2"}, callbackDatas(rows))
	require.Equal(t, "https://drive.google.com/file/d/f1/view", rows[3][0].URL, "the file itself")
	require.Equal(t, "https://drive.google.com/drive/folders/fld", rows[4][0].URL)
}

// callbackDatas is the data of every button, row by row; "" for a link.
func callbackDatas(rows [][]models.InlineKeyboardButton) []string {
	var data []string
	for _, row := range rows {
		for _, btn := range row {
			data = append(data, btn.CallbackData)
		}
	}
	return data
}

// «К списку» leads to exactly the page the card was opened from, and is not
// there when that is not known.
func TestCardKeyboard_backToTheList(t *testing.T) {
	for orig, want := range map[string]string{
		"": "", "s": "d:sb", "s:3": "d:sb:3", "l:auto:2": "d:lc:auto:2", "l:inbox:1": "d:lc:inbox:1", "u": "d:rmu",
	} {
		t.Run(orig, func(t *testing.T) {
			rows := cardView{card: googleCard(docsbot.Document{ID: "1"}, ""), orig: orig}.keyboard().InlineKeyboard

			last := rows[len(rows)-1][0]
			if want == "" {
				require.Equal(t, btnCardMore, last.Text)
				return
			}
			require.Equal(t, btnToList, last.Text)
			require.Equal(t, want, last.CallbackData)
		})
	}
}

func TestFolderURL(t *testing.T) {
	require.Equal(t, "https://drive.google.com/drive/folders/abc_-1", folderURL(docsbot.ProviderGoogle, "abc_-1"))
}

// googleFolderBtn is the folder button of a card in Google Drive.
func googleFolderBtn() string { return fmt.Sprintf(btnOpenFolder, cloudGoogleLoc) }

func TestCardKeyboard_yandexOpenFolder(t *testing.T) {
	tests := []struct {
		name         string
		mod          func(*docsbot.Document) // changes to a backed-up Yandex passport document
		googleChosen bool                    // false: Yandex is the chosen cloud
		oldFolder    bool                    // Card.FileInOldFolder
		noFolder     bool                    // Yandex not configured: no app folder
		wantText     string                  // "" means «Ещё» has the row to itself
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
			wantText: cloudGoogleNom, wantURL: "https://drive.google.com/file/d/r1/view"},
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
			rows := cardView{card: card, orig: "s", yandexFolder: folder}.keyboard().InlineKeyboard

			require.Equal(t, btnCardSend, rows[0][0].Text)
			row := rows[len(rows)-2] // above «К списку»
			require.Equal(t, btnCardMore, row[len(row)-1].Text)
			if tt.wantText == "" {
				require.Len(t, row, 1)
				return
			}
			require.Len(t, row, 2)
			require.Equal(t, tt.wantText, row[0].Text)
			require.Equal(t, tt.wantURL, row[0].URL)
			require.Empty(t, row[0].CallbackData)
		})
	}
}

// buttonTargets are where the buttons lead, per row: the callback data or the URL.
func buttonTargets(kb *models.InlineKeyboardMarkup) [][]string {
	out := make([][]string, len(kb.InlineKeyboard))
	for i, row := range kb.InlineKeyboard {
		for _, btn := range row {
			out[i] = append(out[i], btn.CallbackData+btn.URL)
		}
	}
	return out
}
