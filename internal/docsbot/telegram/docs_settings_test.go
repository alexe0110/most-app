package telegram_test

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// The sections take the place of the message and lead back to the main screen,
// whose first form is the one of the command.
func TestSettings_sections(t *testing.T) {
	yandexOn := telegram.WithYandex(yandexAuth{}, "Most Files")
	b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true}, yandexOn)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Title: "p", TgFileUniqueID: "u1"})
	repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Title: "o", TgFileUniqueID: "u2", BackupStatus: docsbot.BackupPending})

	b.ProcessUpdate(ctx, commandUpdate("settings"))
	require.Equal(t, "⚙️ <b>Настройки</b>\n\n☁️ <b>Google Диск подключён</b>\nОтправка в другие чаты выключена\n\n"+
		"<b>2 документа</b>\n• Только в Telegram — 2\n\nВ очереди на загрузку — 1", telegram.Glyphs(sent.texts[0]))
	require.NotContains(t, sent.markups[0], "auth.example", "a consent link is built where it is offered")

	tests := []struct {
		data     string
		want     string // how the text begins
		wantData []string
	}{
		{"d:st:c", "☁️ <b>Google Диск подключён</b>", []string{"d:tr", "", "d:dca", "d:st"}}, // the link has no data
		{"d:st:d", "📁 <b>Мои данные</b>", []string{"d:exp:s", "d:dd", "d:st"}},
		{"d:st:i", "📤 <b>Отправка в другие чаты выключена</b>", []string{"d:inl:1", "d:st"}},
		{"d:st", telegram.Glyphs(sent.texts[0]), buttonDatas(t, sent.markups[0])},
		{"d:st:zzz", telegram.Glyphs(sent.texts[0]), buttonDatas(t, sent.markups[0])},
	}
	for _, tt := range tests {
		t.Run(tt.data, func(t *testing.T) {
			b.ProcessUpdate(ctx, dataCallback(tt.data))

			require.True(t, strings.HasPrefix(telegram.Glyphs(last(sent.edits)), tt.want), last(sent.edits))
			require.Equal(t, tt.wantData, buttonDatas(t, last(sent.editMarkups)))
			require.Len(t, sent.texts, 1, "the message is edited in place")
		})
	}
}

// Every screen of the settings and the help is drawn whole without custom emoji.
func TestSettingsAndHelp_iconsOff(t *testing.T) {
	b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true},
		telegram.WithCustomEmoji(false), telegram.WithBotUsername("most_files_bot"))
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	b.ProcessUpdate(ctx, commandUpdate("start"))
	seedPassport(repo, "Паспорт", "u1")
	b.ProcessUpdate(ctx, commandUpdate("help"))
	b.ProcessUpdate(ctx, commandUpdate("settings"))
	presses := []string{"d:h:exp", "d:h:cloud", "d:h:pdf", "d:h:chats", "d:st:c", "d:st:d", "d:st:i", "d:dd", "d:ck"}
	for _, data := range presses {
		b.ProcessUpdate(ctx, dataCallback(data))
	}

	tries := sent.attempts()
	require.Len(t, tries, 3+len(presses)+1, "the copy check draws two screens")
	for _, try := range tries {
		require.NotContains(t, try.Get("text"), "tg-emoji")
		require.Equal(t, telegram.Glyphs(try.Get("text")), try.Get("text"))
		require.NotContains(t, try.Get("reply_markup"), "icon_custom_emoji_id")
	}
}

// A press that starts no upload says why, claims nothing and shows the cloud
// section, where the user sees what can be done; the same button works as soon
// as the cloud does.
func TestGroupedUpload_cloudNotReady(t *testing.T) {
	saved := docsbot.Document{BackupStatus: docsbot.BackupNone}
	failed := docsbot.Document{BackupStatus: docsbot.BackupFailed, BackupReason: docsbot.BackupReasonQuota}
	tests := []struct {
		data string
		doc  docsbot.Document
	}{
		{"d:try", saved}, {"d:tr", saved}, {"d:try", failed}, {"d:rta", failed},
	}
	wantScreen := map[string]string{
		"disconnected":    "☁️ <b>Облако не подключено</b>",
		"access lost":     "⚠️ <b>Нет доступа к Google Диску</b>",
		"account unknown": "⚠️ <b>Не удалось проверить аккаунт Google Диска</b>",
	}
	for _, tt := range tests {
		for _, cloud := range docsbottest.UnreadyClouds() {
			t.Run(tt.data+"/"+string(tt.doc.BackupStatus)+"/"+cloud.Name, func(t *testing.T) {
				b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true})
				ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
				tt.doc.UserID, tt.doc.Status, tt.doc.Category, tt.doc.Title = docsbottest.TestUserID, docsbot.StatusSaved, docsbot.CatOther, "Полис"
				doc := repo.Seed(tt.doc)
				cloud.Set(repo)

				b.ProcessUpdate(ctx, onPicker(dataCallback(tt.data)))

				require.Equal(t, doc, repo.Docs[doc.ID], "nothing is claimed")
				require.Equal(t, []string{telegram.ToastCloudNotReady}, sent.answers)
				require.Empty(t, sent.texts)
				require.Len(t, sent.edits, 1)
				require.True(t, strings.HasPrefix(telegram.Glyphs(sent.edits[0]), wantScreen[cloud.Name]), sent.edits[0])
				require.Equal(t, "d:st", last(buttonDatas(t, sent.editMarkups[0])))
				require.NotContains(t, sent.editMarkups[0], `"`+tt.data+`"`, "no button that would do nothing")

				repo.Reconnect()
				b.ProcessUpdate(ctx, dataCallback(tt.data))

				require.Equal(t, "", last(sent.answers))
				require.Contains(t, last(sent.edits), batchRunning)
				require.Equal(t, docsbot.BackupPending, repo.Docs[doc.ID].BackupStatus)
			})
		}
	}
}

// The number on an upload button of the cloud section is what its press
// claims, whatever else the library holds.
func TestSettings_uploadButtonsCountWhatTheyClaim(t *testing.T) {
	const google, yandex = docsbot.ProviderGoogle, docsbot.ProviderYandex
	docs := []docsbot.Document{
		{BackupStatus: docsbot.BackupNone},
		{BackupStatus: docsbot.BackupNone},
		{BackupStatus: docsbot.BackupPending},
		{BackupStatus: docsbot.BackupUploading},
		{BackupStatus: docsbot.BackupTooLarge},
		{BackupStatus: docsbot.BackupBackedUp, BackupProvider: google, RemoteID: "r1"},
		{BackupStatus: docsbot.BackupBackedUp, BackupProvider: google, RemoteID: "r2", SyncStatus: docsbot.SyncMissing},
		{BackupStatus: docsbot.BackupFailed, BackupReason: docsbot.BackupReasonIndependent, BackupProvider: yandex, RemoteID: "app:/a"},
		{BackupStatus: docsbot.BackupFailed, BackupReason: docsbot.BackupReasonManual},
		{BackupStatus: docsbot.BackupFailed, BackupReason: docsbot.BackupReasonUncertain},
		{BackupStatus: docsbot.BackupFailed, BackupReason: docsbot.BackupReasonQuota},
		{BackupStatus: docsbot.BackupFailed, BackupReason: docsbot.BackupReasonRevoked},
		{BackupStatus: docsbot.BackupFailed, BackupReason: docsbot.BackupReasonUnavailable},
		{BackupStatus: docsbot.BackupFailed},
	}
	// An upload of unknown outcome is repeated to Google Drive alone.
	buttons := []struct {
		label, data string
		want        map[docsbot.Provider]int
	}{
		{telegram.BtnRetryUpload, "d:rta", map[docsbot.Provider]int{google: 5, yandex: 4}},
		{telegram.BtnUploadAll, "d:tr", map[docsbot.Provider]int{google: 7, yandex: 6}},
	}
	for _, chosen := range []docsbot.Provider{google, yandex} {
		for _, button := range buttons {
			t.Run(string(chosen)+"/"+button.data, func(t *testing.T) {
				want := button.want[chosen]
				cloud := docsbottest.FakeStorage{IsConnected: true}
				b, sent, repo := newBotClouds(t, slog.New(slog.DiscardHandler), docsbottest.TwoClouds(cloud, cloud))
				repo.Chosen = chosen
				ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
				for i, doc := range docs {
					doc.UserID, doc.Status, doc.Title = docsbottest.TestUserID, docsbot.StatusSaved, fmt.Sprint("d", i)
					repo.Seed(doc)
				}
				before := maps.Clone(repo.Docs)

				b.ProcessUpdate(ctx, dataCallback("d:st:c"))
				require.Contains(t, telegram.Labels(t, last(sent.editMarkups)), fmt.Sprintf("%s (%d)", button.label, want))
				b.ProcessUpdate(ctx, dataCallback(button.data))

				claimed := 0
				for id, doc := range repo.Docs {
					if doc.BackupStatus != before[id].BackupStatus {
						require.Equal(t, claimedStatus(before[id]), doc.BackupStatus)
						claimed++
					}
				}
				require.Equal(t, want, claimed)
				require.Contains(t, last(sent.edits), fmt.Sprintf(telegram.TextStatusProgress, 0, want))
			})
		}
	}
}

// claimedStatus is what a retry makes of doc: a file of unknown fate stays
// «maybe sent».
func claimedStatus(doc docsbot.Document) docsbot.BackupStatus {
	if doc.BackupReason == docsbot.BackupReasonUncertain {
		return docsbot.BackupUploading
	}
	return docsbot.BackupPending
}

// A press that finds nothing to upload says so. The message shows the cloud
// section only when it cannot be the status of uploads started from it.
func TestGroupedUpload_nothingToDo(t *testing.T) {
	const none, pending, done = docsbot.BackupNone, docsbot.BackupPending, docsbot.BackupBackedUp
	tests := []struct {
		name       string
		data       string
		status     docsbot.BackupStatus
		lostButton bool
		wantToast  string
		wantScreen bool
	}{
		{"stale offer", "d:try", done, false, telegram.ToastNothingToTransfer, true},
		{"stale upload button", "d:tr", done, false, telegram.ToastNothingToTransfer, true},
		{"stale retry button", "d:rta", done, false, telegram.ToastNothingToRetry, true},
		{"nothing failed", "d:rta", none, false, telegram.ToastNothingToRetry, true},
		{"offer, uploads on their way", "d:try", pending, false, telegram.ToastNothingToTransfer, false},
		{"upload button, uploads on their way", "d:tr", pending, false, telegram.ToastNothingToTransfer, false},
		{"retry button, uploads on their way", "d:rta", pending, false, telegram.ToastNothingToRetry, false},
		{"the message became a status, all uploaded", "d:tr", done, true, telegram.ToastNothingToTransfer, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true, ExistsRes: true})
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			doc := repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, BackupStatus: tt.status, Title: "x"})
			press := dataCallback(tt.data)
			if !tt.lostButton {
				press = onPicker(press)
			}

			b.ProcessUpdate(ctx, press)

			require.Equal(t, doc, repo.Docs[doc.ID])
			require.Equal(t, []string{tt.wantToast}, sent.answers)
			require.Empty(t, sent.texts)
			if !tt.wantScreen {
				require.Empty(t, sent.edits)
				return
			}
			require.Len(t, sent.edits, 1)
			require.Contains(t, sent.edits[0], fmt.Sprintf(telegram.TextCloudOn, telegram.CloudGoogleNom))
		})
	}
}

// The second press of a double tap leaves the live status the first one drew,
// and the return from the consent page does not take it for the settings.
func TestGroupedUpload_doubleTap(t *testing.T) {
	for _, data := range []string{"d:try", "d:tr", "d:rta"} {
		t.Run(data, func(t *testing.T) {
			msgs := telegram.NewSettingsMessages()
			b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true}, telegram.WithSettingsMessages(msgs))
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			for range 2 {
				repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupFailed, Title: "x"})
			}
			b.ProcessUpdate(ctx, dataCallback("d:st:c"))

			b.ProcessUpdate(ctx, onPicker(dataCallback(data)))
			b.ProcessUpdate(ctx, onPicker(dataCallback(data)))

			require.Len(t, sent.edits, 2, "the section, then the status")
			require.Contains(t, last(sent.edits), fmt.Sprintf(telegram.TextStatusProgress, 0, 2))
			require.Contains(t, []string{telegram.ToastNothingToTransfer, telegram.ToastNothingToRetry}, last(sent.answers))

			e := newNotifierEnv(t)
			notify := telegram.NotifyConnected(e.bot, chatLookup{}, e.svc, slog.New(slog.DiscardHandler), telegram.WithConnectSettings(msgs, e.svc))
			require.NoError(t, notify(t.Context(), currentNotice("google")))
			require.Empty(t, e.api.callsOf("editMessageText"))
		})
	}
}

func TestDeleteData_revokeFailureStillConfirms(t *testing.T) {
	b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{RevokeErr: errors.New("google down"), DisconnectErr: errors.New("google down")})
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Title: "p", TgFileUniqueID: "u1"})

	b.ProcessUpdate(ctx, dataCallback("d:dd"))
	b.ProcessUpdate(ctx, textUpdate("УДАЛИТЬ"))

	require.True(t, has(sent.texts, "Данные удалены"), "sent %q", sent.texts)
	require.False(t, has(sent.texts, "Что-то пошло не так"))
	require.Empty(t, repo.Docs)
}

func TestDeleteData_revokeFailureIsWarnedAndConfirmed(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	b, sent, _ := newBotWith(t, log, docsbottest.FakeStorage{RevokeErr: errors.New("google down"), DisconnectErr: errors.New("google down")})
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

	b.ProcessUpdate(ctx, dataCallback("d:dd"))
	b.ProcessUpdate(ctx, textUpdate("УДАЛИТЬ"))

	require.True(t, has(sent.texts, "Данные удалены"), "sent %q", sent.texts)
	require.Contains(t, buf.String(), `"level":"WARN"`)
	require.Contains(t, buf.String(), "storage revoke incomplete")
	require.NotContains(t, buf.String(), "delete all data", "not treated as a failure")
}

// The Drive folder is named on the screen before Google's consent, where the
// user decides; /start and /settings speak of the cloud in general.
func TestConnectIntro_driveFolder(t *testing.T) {
	b, sent, _ := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithDriveFolder("Most Docs Test"))
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

	b.ProcessUpdate(ctx, commandUpdate("start"))
	b.ProcessUpdate(ctx, dataCallback("d:cna"))

	require.False(t, has(sent.texts[:1], "Most Docs Test"), "sent %q", sent.texts)
	require.True(t, has(sent.texts, "«Most Docs Test»"), "sent %q", sent.texts)
}

func TestDeleteData_confirmation(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Title: "p", TgFileUniqueID: "u1"})

	// Tapping "Удалить мои данные" asks for the exact word.
	b.ProcessUpdate(ctx, dataCallback("d:dd"))
	require.True(t, has(sent.texts, "УДАЛИТЬ"), "prompt asks for the word: %q", sent.texts)

	// A wrong word cancels and leaves the data in place.
	b.ProcessUpdate(ctx, textUpdate("не надо"))
	require.True(t, has(sent.texts, "отменено"), "sent %q", sent.texts)
	require.Len(t, repo.Docs, 1, "data intact after a wrong word")

	// Re-arm, then the exact word deletes everything.
	b.ProcessUpdate(ctx, dataCallback("d:dd"))
	b.ProcessUpdate(ctx, textUpdate("УДАЛИТЬ"))
	require.True(t, has(sent.texts, "Данные удалены"), "sent %q", sent.texts)
	require.Empty(t, repo.Docs, "data deleted after the exact word")
}

// The prompt says what goes and what stays, before the word is typed.
func TestDeleteData_prompt(t *testing.T) {
	b, sent, _ := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

	b.ProcessUpdate(ctx, dataCallback("d:dd"))

	require.Len(t, sent.texts, 1)
	require.Equal(t, "🗑️ <b>Удалить все твои данные?</b>\n"+
		"Удалю документы, категории, сроки с напоминаниями и подключение к облаку.\n\n"+
		"Файлы, уже загруженные в облако, останутся у тебя. Сообщения в этом чате я удалить не могу.\n\n"+
		"Советую сначала забрать документы кнопкой ниже.\n\n"+
		"Чтобы подтвердить, пришли слово <b>УДАЛИТЬ</b>. Любой другой текст отменит удаление.", telegram.Glyphs(sent.texts[0]))
	require.Equal(t, []string{"HTML"}, sent.sendModes)
	require.Equal(t, []string{"📤 " + telegram.BtnExportAll, telegram.BtnCancel}, telegram.Labels(t, sent.markups[0]))
	require.Equal(t, []string{"d:exp", "d:ddn"}, buttonDatas(t, sent.markups[0]))
}

func TestDeleteData_confirmWordIgnoresCaseAndSpaces(t *testing.T) {
	tests := []struct {
		name        string
		reply       string
		wantDeleted bool
	}{
		{"exact", "УДАЛИТЬ", true},
		{"lower case", "удалить", true},
		{"mixed case", "Удалить", true},
		{"surrounding spaces", "  Удалить ", true},
		{"surrounding newline", "удалить\n", true},
		{"another word", "не надо", false},
		{"word inside a sentence", "удалить всё", false},
		{"word with a typo", "удалитъ", false},
		{"latin lookalike", "УДАЛИTЬ", false},
		{"empty", "", false},
		{"only spaces", "   ", false},
		{"command", "/start", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBot(t)
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Title: "p", TgFileUniqueID: "u1"})
			b.ProcessUpdate(ctx, dataCallback("d:dd"))

			b.ProcessUpdate(ctx, textUpdate(tt.reply))

			if tt.wantDeleted {
				require.True(t, has(sent.texts, "Данные удалены"), "sent %q", sent.texts)
				require.Empty(t, repo.Docs)
				return
			}
			require.Len(t, repo.Docs, 1, "data intact")
			require.False(t, has(sent.texts, "Данные удалены"), "sent %q", sent.texts)
		})
	}
}

// The confirmation word goes to the deletion asked for last, not to a prompt
// armed before it.
func TestDeleteData_wordGoesBeforeAnArmedPrompt(t *testing.T) {
	for name, arm := range map[string]string{"rename": "d:rn:", "expiry date": "d:rm:"} {
		t.Run(name, func(t *testing.T) {
			b, sent, repo := newBot(t)
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			doc := seedPassport(repo, "Паспорт", "u1")
			b.ProcessUpdate(ctx, dataCallback(arm+string(doc.ID)))
			b.ProcessUpdate(ctx, dataCallback("d:dd"))

			b.ProcessUpdate(ctx, textUpdate("УДАЛИТЬ"))

			require.NotContains(t, repo.Docs, doc.ID)
			require.True(t, has(sent.texts, "Данные удалены"), "sent %q", sent.texts)
		})
	}
}

func TestDeleteData_confirmationIsSingleUse(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Title: "p", TgFileUniqueID: "u1"})

	b.ProcessUpdate(ctx, dataCallback("d:dd"))
	b.ProcessUpdate(ctx, textUpdate("удалить"))
	b.ProcessUpdate(ctx, textUpdate("удалить"))

	require.Equal(t, 1, strings.Count(strings.Join(sent.snapshot(&sent.texts), "\n"), "Данные удалены"))
	require.Equal(t, telegram.TextDeleteNotAsked, last(sent.snapshot(&sent.texts)), "the second word is not a confirmation any more")
}

func TestDeleteData_wordWithoutPromptIsNotASearch(t *testing.T) {
	tests := []struct {
		name  string
		reply string
	}{
		{"upper case", "УДАЛИТЬ"},
		{"lower case", "удалить"},
		{"spaces", " Удалить "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBot(t)
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Title: "p", TgFileUniqueID: "u1"})

			b.ProcessUpdate(ctx, textUpdate(tt.reply))

			require.Equal(t, []string{telegram.TextDeleteNotAsked}, sent.snapshot(&sent.texts))
			require.Len(t, repo.Docs, 1, "nothing is deleted")
			require.Empty(t, repo.Events, "not counted as a search")
		})
	}
}

func TestDeleteData_otherWordWithoutPromptIsASearch(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	seedPassport(repo, "Удалить после оплаты", "u1")

	b.ProcessUpdate(ctx, textUpdate("удалить после"))

	texts := sent.snapshot(&sent.texts)
	require.Len(t, texts, 1)
	require.Equal(t, found(telegram.TextFoundTitle, 1, telegram.PluralDocumentOne), telegram.Glyphs(texts[0]))
}

func TestDeleteData_cancelButton(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Title: "p", TgFileUniqueID: "u1"})
	b.ProcessUpdate(ctx, dataCallback("d:dd"))
	require.Contains(t, sent.markups[0], "d:ddn", "the prompt has a cancel button")
	require.Contains(t, sent.markups[0], telegram.BtnCancel)

	b.ProcessUpdate(ctx, dataCallback("d:ddn"))

	require.Equal(t, telegram.TextDeleteWrongWord, sent.edits[len(sent.edits)-1], "the prompt turns into the note")
	require.Contains(t, sent.editMarkups[len(sent.editMarkups)-1], `"inline_keyboard":[]`)
	require.Equal(t, []int{7}, sent.editIDs)

	// The confirmation is disarmed: the word no longer deletes anything.
	b.ProcessUpdate(ctx, textUpdate("УДАЛИТЬ"))
	require.Len(t, repo.Docs, 1)
	require.False(t, has(sent.texts, "Данные удалены"), "sent %q", sent.texts)
	require.Equal(t, telegram.TextDeleteNotAsked, last(sent.snapshot(&sent.texts)))
}

func TestDeleteData_cancelButtonWithoutArmedConfirmation(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Title: "p", TgFileUniqueID: "u1"})

	b.ProcessUpdate(ctx, dataCallback("d:ddn"))
	b.ProcessUpdate(ctx, inaccessible(dataCallback("d:ddn")))

	require.Len(t, repo.Docs, 1)
	require.Empty(t, sent.edits, "nothing is armed: no note is shown")
	require.Len(t, sent.markupEdits, 1, "the buttons are removed once; a message Telegram no longer gives is left alone")
}

// The prompt keeps its buttons after the data is gone; a late tap on "Отмена"
// must not claim that the data is still there.
func TestDeleteData_cancelButtonAfterDeletionDoesNotPromiseTheData(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Title: "p", TgFileUniqueID: "u1"})
	b.ProcessUpdate(ctx, dataCallback("d:dd"))
	b.ProcessUpdate(ctx, textUpdate("УДАЛИТЬ"))
	require.Empty(t, repo.Docs)

	b.ProcessUpdate(ctx, dataCallback("d:ddn"))

	require.NotContains(t, strings.Join(sent.snapshot(&sent.edits), "\n"), "данные на месте")
}
