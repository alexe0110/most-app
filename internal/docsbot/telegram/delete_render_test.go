package telegram

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// The question says what the deletion will do to the cloud file before it does
// it, and claims nothing that is not known.
func TestRenderDeleteConfirm(t *testing.T) {
	const google, yandex = docsbot.ProviderGoogle, docsbot.ProviderYandex
	yes := []string{btnDeleteYes, btnCancel}
	only := [][]string{yes}
	withFolder := [][]string{yes, {btnCardOpenFolder}}
	connected := func(p docsbot.Provider) cloudState { return cloudState{active: p, known: true} }
	in := func(p docsbot.Provider, mod func(*docsbot.Document)) docsbot.Document {
		doc := docsbot.Document{BackupStatus: docsbot.BackupBackedUp, BackupProvider: p, RemoteID: "f1", SyncStatus: docsbot.SyncOK}
		if p == yandex {
			doc.RemoteID = "app:/Авто/a.pdf"
		}
		if mod != nil {
			mod(&doc)
		}
		return doc
	}
	failed := func(reason docsbot.BackupReason, remoteID string) docsbot.Document {
		doc := docsbot.Document{BackupStatus: docsbot.BackupFailed, BackupReason: reason, RemoteID: remoteID}
		if remoteID != "" {
			doc.BackupProvider = yandex
		}
		return doc
	}
	const (
		cannotReturn = "Вернуть документ через бота не получится."
		yandexStays  = "Файл на Яндекс Диске я не меняю."
	)
	tests := []struct {
		name  string
		doc   docsbot.Document
		mod   func(*docsbot.Card)
		cloud cloudState
		want  string
		rows  [][]string
	}{
		{"Telegram only", docsbot.Document{BackupStatus: docsbot.BackupNone}, nil, connected(""), cannotReturn, only},
		{"upload queued", docsbot.Document{BackupStatus: docsbot.BackupPending}, nil, connected(google), cannotReturn, only},
		{"upload failed", failed(docsbot.BackupReasonQuota, ""), nil, connected(google), cannotReturn, only},
		{"too large", docsbot.Document{BackupStatus: docsbot.BackupTooLarge}, nil, connected(google), cannotReturn, only},
		{"file gone", in(google, func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncMissing }), nil, connected(google), cannotReturn, only},
		{"file gone from Yandex", in(yandex, func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncMissing }), nil, connected(yandex), cannotReturn, only},

		{"connected Google", in(google, nil), nil, connected(google),
			"Попробую отправить файл в корзину Google Диска. Там он хранится 30\u00a0дней.", only},
		{"Google, account not verified", in(google, nil), func(c *docsbot.Card) { c.Unverified = true }, connected(google),
			"Если подтвердится аккаунт копии, попробую отправить файл в корзину Google Диска. Там он хранится 30\u00a0дней.", only},
		{"Google, another account", in(google, nil), func(c *docsbot.Card) { c.OtherAccount = true }, connected(google),
			"Файл на Google Диске останется: он в другом аккаунте.", only},
		{"Google, not connected", in(google, nil), nil, connected(""),
			"Файл на Google Диске останется: это облако не подключено.", only},
		{"Google, account not verified and not connected", in(google, nil), func(c *docsbot.Card) { c.Unverified = true }, connected(""),
			"Файл на Google Диске останется: это облако не подключено.", only},
		{"Google while Yandex is connected", in(google, nil), func(c *docsbot.Card) { c.Chosen = yandex }, connected(yandex),
			"Файл на Google Диске останется: это облако не подключено.", only},
		{"Google, the connection could not be read", in(google, nil), nil, cloudState{},
			"Не удалось проверить подключение к Google Диску, поэтому не знаю, что будет с файлом там.", only},

		{"Yandex", in(yandex, nil), nil, connected(yandex), yandexStays, withFolder},
		{"Yandex, the connection could not be read: never touched anyway", in(yandex, nil), nil, cloudState{}, yandexStays, withFolder},
		{"Yandex while Google is connected", in(yandex, nil), nil, connected(google), yandexStays, withFolder},
		{"Yandex, another account", in(yandex, nil), func(c *docsbot.Card) { c.OtherAccount = true }, connected(yandex), yandexStays, withFolder},
		{"separate Yandex copy", failed(docsbot.BackupReasonIndependent, "app:/Авто/a.pdf"), nil, connected(yandex), yandexStays, withFolder},

		{"unknown Yandex upload", failed(docsbot.BackupReasonManual, "app:/Авто/a.pdf"), nil, connected(yandex),
			"Последняя операция с файлом на Яндекс Диске не подтверждена. Проверь вручную, остался ли он там.\nФайл <code>a.pdf</code> в папке «Авто».", withFolder},
		{"unknown Yandex upload without a recorded path: no guess", failed(docsbot.BackupReasonManual, ""), nil, connected(yandex),
			"Последняя операция с файлом на Яндекс Диске не подтверждена. Проверь вручную, остался ли он там.", withFolder},
		{"unknown Google upload", failed(docsbot.BackupReasonUncertain, ""), nil, connected(google),
			"Последняя операция с файлом на Google Диске не подтверждена. Проверь вручную, остался ли он там.", only},
		{"unknown Google upload, another cloud chosen since", failed(docsbot.BackupReasonUncertain, ""), func(c *docsbot.Card) { c.Chosen = yandex }, connected(yandex),
			"Последняя операция с файлом на Google Диске не подтверждена. Проверь вручную, остался ли он там.", only},
		{"uploading right now", docsbot.Document{BackupStatus: docsbot.BackupUploading}, nil, connected(google),
			"Последняя операция с файлом на Google Диске не подтверждена. Проверь вручную, остался ли он там.", only},
		{"unknown Google update", in(google, func(d *docsbot.Document) {
			d.SyncStatus, d.SyncReason = docsbot.SyncFailed, docsbot.SyncReasonUncertain
		}), nil, connected(google),
			"Последняя операция с файлом на Google Диске не подтверждена. Проверь вручную, остался ли он там.", only},
		{"update in flight", in(google, func(d *docsbot.Document) {
			d.SyncStatus, d.SyncReason = docsbot.SyncPending, docsbot.SyncReasonInFlight
		}), nil, connected(google),
			"Последняя операция с файлом на Google Диске не подтверждена. Проверь вручную, остался ли он там.", only},
		{"unknown Yandex update", in(yandex, func(d *docsbot.Document) {
			d.SyncStatus, d.SyncReason = docsbot.SyncFailed, docsbot.SyncReasonUncertain
		}), nil, connected(yandex),
			"Последняя операция с файлом на Яндекс Диске не подтверждена. Проверь вручную, остался ли он там.\nФайл <code>a.pdf</code> в папке «Авто».", withFolder},

		{"a reminder to come goes too", docsbot.Document{}, func(c *docsbot.Card) { c.Reminder = &docsbot.Reminder{Ahead: true} }, connected(""),
			"Напоминание отменю.\n" + cannotReturn, only},
		{"a closed reminder is not mentioned", docsbot.Document{}, func(c *docsbot.Card) { c.Reminder = &docsbot.Reminder{} }, connected(""),
			cannotReturn, only},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.doc.ID, tt.doc.Title = "d1", "Полис <1> & Ко"
			card := docsbot.Card{Doc: tt.doc, Chosen: google}
			if tt.mod != nil {
				tt.mod(&card)
			}

			text, kb := renderDeleteConfirm(card, tt.cloud, "Most Files")

			want := "🗑️ <b>Удалить «Полис &lt;1&gt; &amp; Ко»?</b>\n\nДокумент исчезнет из каталога."
			if card.Reminder != nil && card.Reminder.Ahead {
				want += " " + tt.want
			} else {
				want += "\n" + tt.want
			}
			require.Equal(t, want, glyphs(text))
			require.Equal(t, tt.rows, labels(kb))
			require.Equal(t, styleDanger, kb.InlineKeyboard[0][0].Style)
			require.Empty(t, kb.InlineKeyboard[0][1].Style)
			require.Equal(t, []string{"d:dy:d1", "d:dn:d1"}, callbackDatas(kb.InlineKeyboard[:1]))
		})
	}

	_, kb := renderDeleteConfirm(docsbot.Card{Doc: in(yandex, nil)}, connected(yandex), "")
	require.Equal(t, only, labels(kb), "no folder link while Yandex is not configured")
}
