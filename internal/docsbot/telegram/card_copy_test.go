package telegram

import (
	"html"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// The screen names the copy exactly as it was recorded and claims no more than
// is known; the card and the texts around it leave the name out.
func TestRenderCopy(t *testing.T) {
	const (
		legacy   = "app:/Копии Most/00000000-0000-4000-8000-000000000001"
		readable = "app:/Работа/Договор.pdf"
		title    = "☁️ <b>Копия на Яндекс Диске</b>\n\n"
		maybe    = "☁️ <b>Где искать копию на Яндекс Диске</b>\n\nВозможно, копия уже там.\n"
		file     = "Папка «Работа»\nИмя файла\n<code>Договор.pdf</code>"
		kept     = "\n\nЕсли изменишь или удалишь документ в боте, файл на Яндекс Диске останется без изменений."
		keptIf   = "\n\nЕсли копия там есть, изменения и удаление документа в боте её не затронут."
	)
	longName := strings.Repeat("Ж&<>", 60) + ".pdf"
	upload := func(reason docsbot.BackupReason, remoteID string) docsbot.Document {
		return docsbot.Document{BackupStatus: docsbot.BackupFailed, BackupReason: reason, BackupProvider: docsbot.ProviderYandex, RemoteID: remoteID}
	}
	managed := func(sync docsbot.SyncStatus, reason string) docsbot.Document {
		return docsbot.Document{BackupStatus: docsbot.BackupBackedUp, BackupProvider: docsbot.ProviderYandex, RemoteID: readable, SyncStatus: sync, SyncReason: reason}
	}
	unverified := func(c *docsbot.Card) { c.Unverified = true }
	otherAccount := func(c *docsbot.Card) { c.OtherAccount = true }
	tests := []struct {
		name string
		doc  docsbot.Document
		mod  func(*docsbot.Card)
		want string // "" for no screen
		url  string // of «Открыть папку»
	}{
		{"named by the document's id", upload(docsbot.BackupReasonIndependent, legacy), nil,
			title + "Папка «Копии Most»\nИмя файла\n<code>00000000-0000-4000-8000-000000000001</code>" + kept,
			yandexAppURL + "%D0%9A%D0%BE%D0%BF%D0%B8%D0%B8%20Most"},
		{"readable name", upload(docsbot.BackupReasonIndependent, readable), nil, title + file + kept, yandexWorkURL},
		{"name with a suffix", upload(docsbot.BackupReasonIndependent, "app:/Работа/Договор (2).pdf"), nil,
			title + "Папка «Работа»\nИмя файла\n<code>Договор (2).pdf</code>" + kept, yandexWorkURL},
		{"long name with markup", upload(docsbot.BackupReasonIndependent, "app:/Работа/"+longName), nil,
			title + "Папка «Работа»\nИмя файла\n<code>" + html.EscapeString(longName) + "</code>" + kept, yandexWorkURL},
		{"folder with markup", upload(docsbot.BackupReasonIndependent, "app:/A & <b>/a.pdf"), nil,
			title + "Папка «A &amp; &lt;b&gt;»\nИмя файла\n<code>a.pdf</code>" + kept, yandexAppURL + "A%20&%20%3Cb%3E"},
		{"managed copy", managed(docsbot.SyncOK, ""), nil, title + file + kept, yandexWorkURL},
		{"update failed", managed(docsbot.SyncFailed, ""), nil, title + file + kept, yandexWorkURL},
		{"update to be made by hand", managed(docsbot.SyncFailed, docsbot.SyncReasonManual), nil,
			title + "Не удалось подтвердить, что файл совпадает с документом. Проверь его вручную.\n\n" + file + kept, yandexWorkURL},
		{"update to be made by hand, account not verified", managed(docsbot.SyncFailed, docsbot.SyncReasonManual), unverified,
			title + "Не удалось подтвердить, что файл совпадает с документом. Проверь его вручную.\n" +
				"Не удалось подтвердить аккаунт, в который загружал файл.\n\n" + file + kept, yandexWorkURL},
		{"separate copy, its account not recorded", upload(docsbot.BackupReasonIndependent, readable), unverified,
			title + "Не удалось подтвердить аккаунт, в который загружал файл. Проверь файл вручную.\n\n" + file + kept, yandexWorkURL},
		{"update of unknown outcome", managed(docsbot.SyncFailed, docsbot.SyncReasonUncertain), nil,
			title + "Последнее изменение файла не подтверждено. Проверь копию вручную.\n\n" + file + kept, yandexWorkURL},
		{"another account", upload(docsbot.BackupReasonIndependent, readable), otherAccount,
			title + "Копия в другом аккаунте, не в подключённом.\n\n" + file + kept, yandexWorkURL},
		{"account not verified", managed(docsbot.SyncOK, ""), unverified,
			title + "Не удалось подтвердить аккаунт, в который загружал файл. Проверь файл вручную.\n\n" + file + kept, yandexWorkURL},
		{"upload of unknown outcome", upload(docsbot.BackupReasonManual, readable), nil, maybe + "\n" + file + keptIf, yandexWorkURL},
		{"upload of unknown outcome to another account", upload(docsbot.BackupReasonManual, readable), otherAccount,
			maybe + "Загружал в другой аккаунт, не в подключённый.\n\n" + file + keptIf, yandexWorkURL},
		{"upload of unknown outcome, account not verified", upload(docsbot.BackupReasonManual, readable), unverified,
			maybe + "Не удалось подтвердить аккаунт, в который загружал файл. Проверь файл вручную.\n\n" + file + keptIf, yandexWorkURL},

		{"no recorded path", upload(docsbot.BackupReasonIndependent, ""), nil, "", ""},
		{"no recorded path, outcome unknown", upload(docsbot.BackupReasonManual, ""), nil, "", ""},
		{"a path without a folder", upload(docsbot.BackupReasonIndependent, "app:/a.pdf"), nil, "", ""},
		{"the file is gone", managed(docsbot.SyncMissing, ""), nil, "", ""},
		{"upload failed", upload(docsbot.BackupReasonQuota, readable), nil, "", ""},
		{"on Google Drive", docsbot.Document{BackupStatus: docsbot.BackupBackedUp, BackupProvider: docsbot.ProviderGoogle, RemoteID: "f1"}, nil, "", ""},
		{"only in Telegram", docsbot.Document{BackupStatus: docsbot.BackupNone}, nil, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Neither the title nor the category is where the copy is.
			tt.doc.ID, tt.doc.Title, tt.doc.Category = "d1", "Новое название", docsbot.CatAuto
			card := docsbot.Card{Doc: tt.doc, Chosen: docsbot.ProviderYandex, CanUpload: true}
			if tt.mod != nil {
				tt.mod(&card)
			}

			more, moreKB := renderMore(card)
			moreButtons := callbackDatas(moreKB.InlineKeyboard)
			if tt.want == "" {
				_, _, ok := renderCopy(card, "Most Files", false)
				require.False(t, ok)
				require.NotContains(t, moreButtons, "d:cp:d1")
				require.NotContains(t, callbackDatas(cardView{card: card}.keyboard().InlineKeyboard), "d:cp:d1:c")
				return
			}
			require.Contains(t, moreButtons, "d:cp:d1")
			_, name, _ := copyFile(tt.doc)
			for _, text := range []string{cardText(card), more} {
				require.NotContains(t, text, html.EscapeString(name))
				require.NotContains(t, text, "папке «")
			}

			text, kb, ok := renderCopy(card, "Most Files", false)
			require.True(t, ok)
			require.Equal(t, tt.want, glyphs(text))
			require.Equal(t, [][]string{{"Открыть папку"}, {"Назад", "К документу"}}, labels(kb))
			require.Equal(t, [][]string{{tt.url}, {"d:m:d1", "d:cb:d1"}}, buttonTargets(kb))

			fromCard, kb, _ := renderCopy(card, "Most Files", true)
			require.Equal(t, text, fromCard)
			require.Equal(t, [][]string{{"Открыть папку"}, {"Назад"}}, labels(kb))
			require.Equal(t, [][]string{{tt.url}, {"d:cb:d1"}}, buttonTargets(kb))

			_, kb, _ = renderCopy(card, "", true)
			require.Equal(t, [][]string{{"Назад"}}, labels(kb), "no folder link while Yandex is not configured")
		})
	}
}
