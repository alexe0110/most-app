package telegram_test

import (
	"cmp"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
)

// A failed sync shows the document card with the button that fits the cause:
// retry, reconnect (with the consent link) or re-upload.
func TestNotifier_SyncOutcome(t *testing.T) {
	tests := []struct {
		name       string
		sync       docsbot.SyncStatus
		reason     string
		chosen     docsbot.Provider // "" keeps Google
		wantText   string
		wantButton string // "" when nothing can mend it
	}{
		{name: "failed", sync: docsbot.SyncFailed, wantText: "Не удалось обновить файл на Google Диске. Изменения сохранены в Telegram.", wantButton: telegram.BtnRetrySync},
		{name: "revoked", sync: docsbot.SyncFailed, reason: docsbot.SyncReasonRevoked,
			wantText: "Нет доступа к Google Диску. Файл можно получить в Telegram. Чтобы проверить копию, подключи тот же аккаунт Google.", wantButton: telegram.BtnReconnect},
		{name: "revoked, another cloud is chosen: its consent would not help", sync: docsbot.SyncFailed, reason: docsbot.SyncReasonRevoked, chosen: docsbot.ProviderYandex,
			wantText: "Нет доступа к Google Диску. Файл можно получить в Telegram. Чтобы проверить копию, подключи тот же аккаунт Google."},
		{name: "missing", sync: docsbot.SyncMissing, wantText: "Файла нет на Google Диске. Документ остался в Telegram.", wantButton: telegram.BtnReupload},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newNotifierEnv(t)
			e.repo.Chosen = cmp.Or(tt.chosen, docsbot.ProviderGoogle)
			n := telegram.NewNotifier(e.bot, e.notifierDeps(), telegram.WithNotifierYandexFolder("Most Files"))
			doc := e.repo.Seed(docsbot.Document{
				UserID: docsbottest.TestUserID, Title: "Doc", Category: docsbot.CatPassport,
				BackupStatus: docsbot.BackupBackedUp, RemoteID: "F1", SyncStatus: tt.sync, SyncReason: tt.reason,
			})

			require.NoError(t, n.SyncOutcome(t.Context(), docsbottest.TestUserID, doc.ID))

			sends := e.api.callsOf("sendMessage")
			require.Len(t, sends, 1)
			require.Equal(t, "🪪 <b>Doc</b>\nПаспорт и ID\n\n⚠️ "+tt.wantText, telegram.Glyphs(sends[0].text))
			if tt.wantButton == "" {
				require.Equal(t, []string{"📤 " + telegram.BtnCardSend, "Google Диск", telegram.BtnCardMore}, telegram.Labels(t, sends[0].markup))
				return
			}
			require.Contains(t, sends[0].markup, tt.wantButton)
		})
	}
}

// A blocked bot is routine: the failed send is not an error the worker would log.
func TestNotifier_SyncOutcome_blockedBotIsNotAnError(t *testing.T) {
	e := newNotifierEnv(t)
	e.api.blocked = true
	doc := e.repo.Seed(docsbot.Document{
		UserID: docsbottest.TestUserID, Title: "Doc", Category: docsbot.CatPassport,
		BackupStatus: docsbot.BackupBackedUp, RemoteID: "F1", SyncStatus: docsbot.SyncFailed,
	})

	require.NoError(t, e.n.SyncOutcome(t.Context(), docsbottest.TestUserID, doc.ID))
}

func TestNotifier_SyncOutcome_unknownDocumentSendsNothing(t *testing.T) {
	e := newNotifierEnv(t)

	require.NoError(t, e.n.SyncOutcome(t.Context(), docsbottest.TestUserID, "missing"))

	require.Empty(t, e.api.callsOf("sendMessage"))
}

func TestNotifier_RemoteKept(t *testing.T) {
	tests := []struct {
		name      string
		provider  docsbot.Provider
		blocked   bool
		wantSends int
		wantText  string
	}{
		{name: "tells the file stayed in Drive", provider: docsbot.ProviderGoogle, wantSends: 1,
			wantText: "⚠️ Документ удалён. Не удалось подтвердить удаление файла на Google Диске. Проверь облако."},
		{name: "names Yandex Disk", provider: docsbot.ProviderYandex, wantSends: 1,
			wantText: "⚠️ Документ удалён. Не удалось подтвердить удаление файла на Яндекс Диске. Проверь облако."},
		{name: "blocked bot is not an error", provider: docsbot.ProviderGoogle, blocked: true, wantSends: 1,
			wantText: "⚠️ Документ удалён. Не удалось подтвердить удаление файла на Google Диске. Проверь облако."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newNotifierEnv(t)
			e.api.blocked = tt.blocked

			require.NoError(t, e.n.RemoteKept(t.Context(), docsbottest.TestUserID, tt.provider))

			sends := e.api.callsOf("sendMessage")
			require.Len(t, sends, tt.wantSends)
			require.Equal(t, tt.wantText, telegram.Glyphs(sends[0].text))
		})
	}
}

func TestNotifier_RemoteKept_unknownChatIsAnError(t *testing.T) {
	e := newNotifierEnv(t)
	deps := e.notifierDeps()
	deps.Users = failingLookup{err: errors.New("boom")}
	n := telegram.NewNotifier(e.bot, deps)

	require.Error(t, n.RemoteKept(t.Context(), docsbottest.TestUserID, docsbot.ProviderGoogle))
	require.Empty(t, e.api.callsOf("sendMessage"))
}

// A Yandex document's card links to its category folder, and only when the
// Notifier knows the app folder.
func TestNotifier_SyncOutcome_yandexOpenFolder(t *testing.T) {
	const folderLink = "https://disk.yandex.ru/client/disk/%D0%9F%D1%80%D0%B8%D0%BB%D0%BE%D0%B6%D0%B5%D0%BD%D0%B8%D1%8F/Most%20Files/%D0%9F%D0%B0%D1%81%D0%BF%D0%BE%D1%80%D1%82%20%D0%B8%20ID"
	for _, folder := range []string{"Most Files", ""} {
		t.Run("folder="+folder, func(t *testing.T) {
			e := newNotifierEnv(t)
			n := telegram.NewNotifier(e.bot, e.notifierDeps(), telegram.WithNotifierYandexFolder(folder))
			doc := e.repo.Seed(docsbot.Document{
				UserID: docsbottest.TestUserID, Title: "Doc", Category: docsbot.CatPassport, BackupStatus: docsbot.BackupBackedUp,
				RemoteID: "app:/Паспорт и ID/a.pdf", BackupProvider: docsbot.ProviderYandex, SyncStatus: docsbot.SyncFailed, SyncReason: docsbot.SyncReasonUncertain,
			})

			require.NoError(t, n.SyncOutcome(t.Context(), docsbottest.TestUserID, doc.ID))

			sends := e.api.callsOf("sendMessage")
			require.Len(t, sends, 1)
			require.Contains(t, sends[0].markup, `"d:cp:`+string(doc.ID)+`:c"`, "the way to the copy's name")
			require.Equal(t, folder != "", strings.Contains(sends[0].markup, folderLink), sends[0].markup)
			require.Equal(t, folder != "", strings.Contains(sends[0].markup, telegram.BtnCardOpenFolder), sends[0].markup)
		})
	}
}
