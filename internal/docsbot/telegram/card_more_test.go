package telegram

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
)

func TestRenderMore(t *testing.T) {
	pdf := docsbot.Document{Kind: docsbot.KindDocument, MIME: "application/pdf", Category: docsbot.CatInsurance, FileSize: 340 * 1024, PageCount: 2}
	word := docsbot.Document{Kind: docsbot.KindDocument, MIME: "application/msword", Category: docsbot.CatInsurance}
	yandexCopy := docsbot.Document{Kind: docsbot.KindDocument, MIME: "application/pdf", Category: docsbot.CatInsurance, BackupStatus: docsbot.BackupFailed,
		BackupReason: docsbot.BackupReasonIndependent, BackupProvider: docsbot.ProviderYandex, RemoteID: "app:/Страховки/a.pdf"}
	googleCopy := docsbot.Document{Kind: docsbot.KindDocument, MIME: "application/pdf", Category: docsbot.CatInsurance,
		BackupStatus: docsbot.BackupBackedUp, BackupProvider: docsbot.ProviderGoogle, RemoteID: "f1"}
	first := []string{"Переименовать", "Категория"}
	tests := []struct {
		name     string
		doc      docsbot.Document
		reminder bool
		want     string // the line below the title
		rows     [][]string
	}{
		{"convertible, no expiry", pdf, false, "Страховки · PDF · 2\u00a0стр. · 340\u00a0КБ",
			[][]string{first, {"Указать срок", "Преобразовать"}, {"Удалить документ"}, {"К документу"}}},
		{"convertible, with an expiry", pdf, true, "Страховки · PDF · 2\u00a0стр. · 340\u00a0КБ",
			[][]string{first, {"Срок и напоминание"}, {"Преобразовать"}, {"Удалить документ"}, {"К документу"}}},
		{"not convertible, no expiry", word, false, "Страховки · DOC",
			[][]string{first, {"Указать срок"}, {"Удалить документ"}, {"К документу"}}},
		{"not convertible, with an expiry", word, true, "Страховки · DOC",
			[][]string{first, {"Срок и напоминание"}, {"Удалить документ"}, {"К документу"}}},
		{"photo", docsbot.Document{Kind: docsbot.KindPhoto, Category: docsbot.CatInsurance}, false, "Страховки · Фото",
			[][]string{first, {"Указать срок", "Преобразовать"}, {"Удалить документ"}, {"К документу"}}},
		{"png", docsbot.Document{Kind: docsbot.KindDocument, MIME: "image/png", Category: docsbot.CatInsurance}, false, "Страховки · PNG",
			[][]string{first, {"Указать срок", "Преобразовать"}, {"Удалить документ"}, {"К документу"}}},
		{"heic is not converted", docsbot.Document{Kind: docsbot.KindDocument, MIME: "image/heic", Category: docsbot.CatInsurance}, false, "Страховки · HEIC",
			[][]string{first, {"Указать срок"}, {"Удалить документ"}, {"К документу"}}},
		{"a copy on Yandex Disk", yandexCopy, false, "Страховки · PDF",
			[][]string{first, {"Указать срок", "Преобразовать"}, {"Копия в облаке"}, {"Удалить документ"}, {"К документу"}}},
		{"a copy on Yandex Disk, with an expiry", yandexCopy, true, "Страховки · PDF",
			[][]string{first, {"Срок и напоминание"}, {"Преобразовать"}, {"Копия в облаке"}, {"Удалить документ"}, {"К документу"}}},
		{"a copy on Google Drive", googleCopy, false, "Страховки · PDF",
			[][]string{first, {"Указать срок", "Преобразовать"}, {"Удалить документ"}, {"К документу"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.doc.ID, tt.doc.Title, tt.doc.CreatedAt = "d1", "Полис & Ко", time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
			card := docsbot.Card{Doc: tt.doc}
			if tt.reminder {
				card.Reminder = &docsbot.Reminder{Ahead: true}
			}

			text, kb := renderMore(card)

			require.Equal(t, "🛡️ <b>Полис &amp; Ко</b>\n"+tt.want+"\nСохранён 25.12.2026", glyphs(text))
			require.Equal(t, tt.rows, labels(kb))
			data := callbackDatas(kb.InlineKeyboard)
			require.Equal(t, []string{"d:rn:d1", "d:chc:d1", "d:rm:d1"}, data[:3])
			require.Equal(t, []string{"d:del:d1", "d:cb:d1"}, data[len(data)-2:])
		})
	}

	inbox, kb := renderMore(docsbot.Card{Doc: docsbot.Document{ID: "d1", Category: docsbot.CatInbox}})
	require.Contains(t, inbox, "Входящие")
	require.Equal(t, "d:chc:d1", kb.InlineKeyboard[0][1].CallbackData, "the same classification as on the card")
}
