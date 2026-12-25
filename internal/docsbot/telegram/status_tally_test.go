package telegram

import (
	"cmp"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// separateCopy is a document whose upload made a separate copy on Yandex Disk.
func separateCopy(account docsbot.AccountKey) docsbot.Document {
	doc := batchDoc("Скан", docsbot.CatWork, docsbot.BackupFailed, docsbot.BackupReasonIndependent)
	doc.RemoteID, doc.BackupProvider, doc.BackupAccount = "app:/Работа/Скан", docsbot.ProviderYandex, account
	return doc
}

// troubleCase is one way a document of a batch ends without a confirmed copy.
type troubleCase struct {
	name   string
	chosen docsbot.Provider // "" is Google
	doc    docsbot.Document
	want   string // about this document alone
	retry  bool
}

func troubleCases() []troubleCase {
	const google, yandex = docsbot.ProviderGoogle, docsbot.ProviderYandex
	failed := func(reason docsbot.BackupReason) docsbot.Document {
		return batchDoc("Скан", docsbot.CatWork, docsbot.BackupFailed, reason)
	}
	copyIn := func(p docsbot.Provider, account docsbot.AccountKey) docsbot.Document {
		doc := batchDoc("Скан", docsbot.CatWork, docsbot.BackupBackedUp, "")
		doc.BackupProvider, doc.BackupAccount = p, account
		return doc
	}
	uncertain, missing := failed(docsbot.BackupReasonUncertain), copyIn(google, "a")
	uncertain.BackupProvider, missing.SyncStatus = google, docsbot.SyncMissing
	const unknown = "<b>Не удалось проверить загрузку: «Скан»</b>\nПроверь папку %s. Возможно, копия уже там. Подробнее — в карточке документа."
	return []troubleCase{
		{"no space", "", failed(docsbot.BackupReasonQuota),
			"<b>Не загрузил «Скан»</b>\nНа Google Диске нет места. Освободи место и повтори загрузку.", true},
		{"no space on Yandex Disk", yandex, failed(docsbot.BackupReasonQuota),
			"<b>Не загрузил «Скан»</b>\nНа Яндекс Диске нет места. Освободи место и повтори загрузку.", true},
		{"access lost", "", failed(docsbot.BackupReasonRevoked),
			"<b>Не загрузил «Скан»</b>\nЯ потерял доступ к Google Диску. Подключи его заново в /settings и повтори загрузку.", true},
		{"unavailable", "", failed(docsbot.BackupReasonUnavailable),
			"<b>Не загрузил «Скан»</b>\nЗагрузка не завершилась. Попробуй повторить её.", true},
		{"no reason", "", failed(""),
			"<b>Не загрузил «Скан»</b>\nЗагрузка не завершилась. Попробуй повторить её.", true},
		{"a reason the bot does not know", "", failed("weird"),
			"<b>Не загрузил «Скан»</b>\nЗагрузка не завершилась. Попробуй повторить её.", true},
		{"outcome unknown", "", uncertain, fmt.Sprintf(unknown, "на Google Диске"), false},
		{"outcome unknown, the cloud not recorded", "", failed(docsbot.BackupReasonUncertain), fmt.Sprintf(unknown, "в облаке"), false},
		{"outcome unknown on Yandex Disk", yandex, failed(docsbot.BackupReasonManual), fmt.Sprintf(unknown, "на Яндекс Диске"), false},
		{"too large", "", batchDoc("Скан", docsbot.CatWork, docsbot.BackupTooLarge, ""),
			"<b>Только в Telegram: «Скан»</b>\nФайлы больше 20\u00a0МБ в облако не загружаю.", false},
		{"only in Telegram", "", batchDoc("Скан", docsbot.CatWork, docsbot.BackupNone, ""), "<b>Только в Telegram: «Скан»</b>", false},
		{"the file is gone", "", missing, "<b>Файла нет на Google Диске: «Скан»</b>\nОткрой документ, чтобы загрузить его заново.", false},
		{"account not verified", "", copyIn(google, ""), "<b>Аккаунт копии не проверен: «Скан»</b>", false},
		{"another account", "", copyIn(google, "b"), "<b>Копия в другом аккаунте: «Скан»</b>", false},
		{"another cloud", "", copyIn(yandex, "a"), "<b>Копия в другом облаке: «Скан»</b>", false},
		{"separate copy in another account", yandex, separateCopy("b"), "<b>Копия в другом аккаунте: «Скан»</b>", false},
		{"separate copy in another cloud", "", separateCopy("a"), "<b>Копия в другом облаке: «Скан»</b>", false},
	}
}

// Whatever keeps a document out of the cloud is said once for all of its kind,
// before the uploaded ones. The retry button counts exactly the documents the
// domain would repeat.
func TestRenderStatusMessage_troubles(t *testing.T) {
	for _, tt := range troubleCases() {
		chosen := cmp.Or(tt.chosen, docsbot.ProviderGoogle)
		cloud := cloudOf(chosen).LocTitle
		ok := batchDoc("Акт", docsbot.CatWork, docsbot.BackupBackedUp, "")
		ok.BackupProvider = chosen
		label, reason, _ := strings.Cut(tt.want, "«Скан»</b>")
		mixes := []struct {
			name     string
			lines    []docsbot.Document
			want     string
			wantText int // documents the button repeats when it may
		}{
			{"alone", batchOf(1, tt.doc), "☁️ <b>" + cloud + " — 0 из 1</b>\nДокумент есть в Telegram.\n\n" + tt.want, 1},
			{"with a success", []docsbot.Document{ok, tt.doc}, "☁️ <b>" + cloud + " — 1 из 2</b>\nВсе 2 документа есть в Telegram.\n\n" + tt.want +
				"\n\n📁 Работа · 1\n<blockquote expandable>• Акт</blockquote>", 1},
			{"all of them", batchOf(3, tt.doc), "☁️ <b>" + cloud + " — 0 из 3</b>\nВсе 3 документа есть в Telegram.\n\n" +
				label + "3 документа</b>\n• Скан\n• Скан\n• Скан" + reason, 3},
		}
		for _, mix := range mixes {
			t.Run(tt.name+"/"+mix.name, func(t *testing.T) {
				text, kb := renderStatusMessage(docsbot.StatusView{Message: batchMsg, Lines: mix.lines, Chosen: chosen, Active: true, Account: "a"}, "", "")

				require.Equal(t, mix.want, glyphs(text))
				require.Equal(t, tt.retry, tt.doc.UploadRetryable())
				if !tt.retry {
					require.Equal(t, [][]string{{btnMyDocs}}, labels(kb))
					return
				}
				require.Equal(t, [][]string{{fmt.Sprintf("Повторить загрузку (%d)", mix.wantText)}, {btnMyDocs}}, labels(kb))
				require.Equal(t, "d:rsm:sm", kb.InlineKeyboard[0][0].CallbackData)
			})
		}
	}
}

// A failed upload that could be repeated, but not under this connection, has no
// button: the message says once where to go. A loss of access says it already.
func TestRenderStatusMessage_noCloudToRepeatTo(t *testing.T) {
	const note = "\n\nЧтобы повторить загрузку, проверь облако в /settings."
	failed := func(reason docsbot.BackupReason) docsbot.Document {
		return batchDoc("Скан", docsbot.CatWork, docsbot.BackupFailed, reason)
	}
	quota, revoked := failed(docsbot.BackupReasonQuota), failed(docsbot.BackupReasonRevoked)
	pending := batchDoc("Акт", docsbot.CatWork, docsbot.BackupPending, "")
	clouds := []struct {
		name string
		view docsbot.StatusView
	}{
		{"disconnected", docsbot.StatusView{}},
		{"access lost", docsbot.StatusView{Chosen: docsbot.ProviderGoogle, Account: "a"}},
		{"account unknown", docsbot.StatusView{Chosen: docsbot.ProviderGoogle, Active: true}},
	}
	tests := []struct {
		name     string
		lines    []docsbot.Document
		wantEnd  string // what the troubles end with
		wantRows [][]string
	}{
		{"no space", batchOf(2, quota), "Освободи место и повтори загрузку." + note, [][]string{{btnMyDocs}}},
		{"access was lost", batchOf(2, revoked), "Подключи его заново в /settings и повтори загрузку.", [][]string{{btnMyDocs}}},
		{"several reasons", []docsbot.Document{quota, revoked}, "повтори загрузку." + note, [][]string{{btnMyDocs}}},
		{"nothing to repeat", batchOf(2, failed(docsbot.BackupReasonUncertain)), "Подробнее — в карточке документа.", [][]string{{btnMyDocs}}},
		{"still running", []docsbot.Document{quota, pending}, "Освободи место и повтори загрузку." + note, nil},
	}
	for _, tt := range tests {
		for _, cloud := range clouds {
			t.Run(tt.name+"/"+cloud.name, func(t *testing.T) {
				cloud.view.Message, cloud.view.Lines = batchMsg, tt.lines

				text, kb := renderStatusMessage(cloud.view, "", "")

				require.True(t, strings.HasSuffix(text, tt.wantEnd), text)
				if tt.wantRows == nil {
					require.Nil(t, kb)
					return
				}
				require.Equal(t, tt.wantRows, labels(kb))
			})
		}
	}
}

// With no cloud chosen the recorded copies count where they are: none of them is
// in «another» cloud, and the message names theirs.
func TestRenderStatusMessage_noCloudChosen(t *testing.T) {
	copyOf := batchDoc("Акт", docsbot.CatWork, docsbot.BackupBackedUp, "")
	quota := batchDoc("Скан", docsbot.CatWork, docsbot.BackupFailed, docsbot.BackupReasonQuota)
	missing := copyOf
	missing.SyncStatus = docsbot.SyncMissing
	const (
		inTelegram = "\nВсе %d документа есть в Telegram.\n\n"
		noSpace    = "<b>Не загрузил «Скан»</b>\nВ облаке нет места. Освободи место и повтори загрузку.\n\nЧтобы повторить загрузку, проверь облако в /settings."
		separate   = "\n\nКопии на Яндекс Диске отдельные: если изменишь документ здесь, они не обновятся."
	)
	tests := []struct {
		name  string
		lines []docsbot.Document
		want  string
	}{
		{"copies in Google and a failure", append(batchOf(3, copyOf), quota), "☁️ <b>На Google Диске — 3 из 4</b>" + fmt.Sprintf(inTelegram, 4) + noSpace +
			"\n\n📁 Работа · 3\n<blockquote expandable>• Акт\n• Акт\n• Акт</blockquote>"},
		{"separate copies in Yandex and a failure", append(batchOf(2, separateCopy("a")), quota), "☁️ <b>На Яндекс Диске — 2 из 3</b>" + fmt.Sprintf(inTelegram, 3) + noSpace +
			"\n\n📁 Работа · 2\n<blockquote expandable>• Скан\n• Скан</blockquote>" + separate},
		{"all in Google", batchOf(3, copyOf), "☁️ <b>Загрузил 3 документа на Google Диск</b>\n\n📁 Работа · 3"},
		{"in both clouds", []docsbot.Document{copyOf, separateCopy("a")}, "☁️ <b>Загрузил 2 документа в облако</b>\n\n📁 Работа · 2" + separate},
		{"in both clouds and a failure", []docsbot.Document{copyOf, separateCopy("a"), quota}, "☁️ <b>В облаке — 2 из 3</b>" + fmt.Sprintf(inTelegram, 3) + noSpace +
			"\n\n📁 Работа · 2\n<blockquote expandable>• Акт\n• Скан</blockquote>" + separate},
		{"one of the files is gone", []docsbot.Document{copyOf, missing}, "☁️ <b>На Google Диске — 1 из 2</b>" + fmt.Sprintf(inTelegram, 2) +
			"<b>Файла нет на Google Диске: «Акт»</b>\nОткрой документ, чтобы загрузить его заново.\n\n📁 Работа · 1\n<blockquote expandable>• Акт</blockquote>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, kb := renderStatusMessage(docsbot.StatusView{Message: batchMsg, Lines: tt.lines}, "Most Files", "")
			require.Equal(t, tt.want, glyphs(text))
			require.Equal(t, [][]string{{btnMyDocs}}, labels(kb))
		})
	}
}

// Reasons come in one order whatever the order of the documents: first what the
// user can mend. Each is explained once, and names its own documents.
func TestRenderStatusMessage_mixedTroubles(t *testing.T) {
	named := func(title string, st docsbot.BackupStatus, reason docsbot.BackupReason) docsbot.Document {
		return batchDoc(title, docsbot.CatWork, st, reason)
	}
	text, kb := renderGoogleStatus(batchMsg, []docsbot.Document{
		named("Видео", docsbot.BackupTooLarge, ""),
		named("Чек", docsbot.BackupFailed, docsbot.BackupReasonUncertain),
		named("Акт (1)", docsbot.BackupFailed, docsbot.BackupReasonUnavailable),
		named("Акт (2)", docsbot.BackupBackedUp, ""),
		named("Акт (3)", docsbot.BackupFailed, docsbot.BackupReasonQuota),
		named("Акт (4)", docsbot.BackupFailed, docsbot.BackupReasonQuota),
	}, nil)

	require.Equal(t, "☁️ <b>На Google Диске — 1 из 6</b>\nВсе 6 документов есть в Telegram.\n\n"+
		"<b>Не загрузил 2 документа</b>\n• Акт (3)\n• Акт (4)\nНа Google Диске нет места. Освободи место и повтори загрузку.\n\n"+
		"<b>Не загрузил «Акт (1)»</b>\nЗагрузка не завершилась. Попробуй повторить её.\n\n"+
		"<b>Не удалось проверить загрузку: «Чек»</b>\nПроверь папку в облаке. Возможно, копия уже там. Подробнее — в карточке документа.\n\n"+
		"<b>Только в Telegram: «Видео»</b>\nФайлы больше 20\u00a0МБ в облако не загружаю.\n\n"+
		"📁 Работа · 1\n<blockquote expandable>• Акт (2)</blockquote>", glyphs(text))
	require.Equal(t, [][]string{{"Повторить загрузку (3)"}, {btnMyDocs}}, labels(kb))
}

// «Все документы есть в Telegram» is said only when the bot knows it.
func TestRenderStatusMessage_notEverythingIsSaved(t *testing.T) {
	unsaved := batchDoc("Акт", docsbot.CatWork, docsbot.BackupFailed, docsbot.BackupReasonQuota)
	unsaved.Status = docsbot.StatusPending
	text, _ := renderGoogleStatus(batchMsg, []docsbot.Document{batchDoc("Скан", docsbot.CatWork, docsbot.BackupBackedUp, ""), unsaved}, nil)

	require.True(t, strings.HasPrefix(glyphs(text), "☁️ <b>На Google Диске — 1 из 2</b>\n\n<b>Не загрузил «Акт»</b>\n"), text)
	require.NotContains(t, text, "есть в Telegram")
}

// Separate copies on Yandex Disk are uploaded files; that the bot will not
// change them later is said once for the batch.
func TestRenderStatusMessage_separateCopies(t *testing.T) {
	const note = "\n\nКопии на Яндекс Диске отдельные: если изменишь документ здесь, они не обновятся."
	quota := batchDoc("Акт", docsbot.CatWork, docsbot.BackupFailed, docsbot.BackupReasonQuota)
	pending := batchDoc("Акт", docsbot.CatWork, docsbot.BackupPending, "")
	tests := []struct {
		name  string
		lines []docsbot.Document
		want  string
		rows  [][]string
	}{
		{"all of them", batchOf(4, separateCopy("a")), "☁️ <b>Загрузил 4 документа на Яндекс Диск</b>\n\n📁 Работа · 4" + note, [][]string{{btnMyDocs}}},
		{"the account is not recorded", batchOf(2, separateCopy("")), "☁️ <b>Загрузил 2 документа на Яндекс Диск</b>\n\n📁 Работа · 2" + note, [][]string{{btnMyDocs}}},
		{"with a failure", append(batchOf(3, separateCopy("a")), quota),
			"☁️ <b>На Яндекс Диске — 3 из 4</b>\nВсе 4 документа есть в Telegram.\n\n" +
				"<b>Не загрузил «Акт»</b>\nНа Яндекс Диске нет места. Освободи место и повтори загрузку.\n\n" +
				"📁 Работа · 3\n<blockquote expandable>• Скан\n• Скан\n• Скан</blockquote>" + note,
			[][]string{{"Повторить загрузку (1)"}, {btnMyDocs}}},
		{"still running", []docsbot.Document{separateCopy("a"), pending},
			"☁️ <b>Загружаю на Яндекс Диск</b>\n\n<b>Сохранил 2 документа в категории «Работа».</b>\nЗагрузил 1 из 2\n▰▰▰▱▱▱▱\n\n" +
				"📁 Работа · 1\n<blockquote expandable>• Скан</blockquote>", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, kb := renderStatusMessage(docsbot.StatusView{Message: batchMsg, Lines: tt.lines, Chosen: docsbot.ProviderYandex, Active: true, Account: "a"}, "Most Files", "")
			require.Equal(t, tt.want, glyphs(text))
			if tt.rows == nil {
				require.Nil(t, kb)
				return
			}
			require.Equal(t, tt.rows, labels(kb))
		})
	}
}
