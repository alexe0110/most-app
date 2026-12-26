package telegram_test

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// yandexCopy records the copy of a seeded document on Yandex Disk.
func yandexCopy(repo *docsbottest.FakeRepo, id docsbot.DocumentID, reason docsbot.BackupReason, remoteID string) {
	doc := repo.Docs[id]
	doc.BackupStatus, doc.BackupReason, doc.RemoteID = docsbot.BackupFailed, reason, remoteID
	doc.BackupProvider, doc.BackupAccount = docsbot.ProviderYandex, docsbottest.AccountA
	repo.Docs[id] = doc
}

// A press shows the copy with a way back to where it was made; a button that has
// outlived the record brings the card back, on a live status with its retry.
func TestCopy_press(t *testing.T) {
	const recorded = "app:/Работа/Договор (2).pdf"
	tests := []struct {
		name     string
		arg      string
		reason   docsbot.BackupReason
		remoteID string
		want     string
		buttons  []string
	}{
		{"from «Ещё»", "", docsbot.BackupReasonIndependent, recorded, "<code>Договор (2).pdf</code>", []string{"Открыть папку", "Назад", "К документу"}},
		{"from the card", ":c", docsbot.BackupReasonManual, recorded, "<code>Договор (2).pdf</code>", []string{"Открыть папку", "Назад"}},
		{"an argument the bot does not know", ":zzz", docsbot.BackupReasonIndependent, recorded, "<code>Договор (2).pdf</code>", []string{"Открыть папку", "Назад", "К документу"}},
		{"the path is not recorded any more", ":c", docsbot.BackupReasonIndependent, "", "☁️ Telegram · Яндекс Диск", []string{"📤 Прислать файл", "Открыть папку", "Ещё"}},
		{"repeated and failed since", "", docsbot.BackupReasonUnavailable, "", "⚠️ Не удалось загрузить на Яндекс Диск.", []string{"📤 Прислать файл", "Повторить загрузку", "Ещё"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cloud := docsbottest.FakeStorage{IsConnected: true, ExistsRes: true}
			var logs bytes.Buffer
			b, sent, repo := newBotClouds(t, slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})), docsbottest.TwoClouds(cloud, cloud), telegram.WithYandex(yandexAuth{}, "Most Files"))
			repo.Chosen = docsbot.ProviderYandex
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			id := seedPending(repo, 1)[0]
			pick(ctx, b, id, 11)
			yandexCopy(repo, id, tt.reason, tt.remoteID)

			b.ProcessUpdate(ctx, dataCallbackMsg(11, "d:cp:"+string(id)+tt.arg))

			require.Contains(t, telegram.Glyphs(last(sent.edits)), tt.want)
			require.Equal(t, tt.buttons, telegram.Labels(t, last(sent.editMarkups)))
			require.Equal(t, 11, sent.editIDs[len(sent.editIDs)-1], "in the same message")
			screen := last(sent.edits)
			b.ProcessUpdate(ctx, dataCallbackMsg(11, "d:cp:"+string(id)+tt.arg))
			require.Equal(t, screen, last(sent.edits), "a second tap draws the same screen")
			require.NotContains(t, logs.String(), "Договор")

			b.ProcessUpdate(ctx, dataCallbackMsg(11, "d:cb:"+string(id)))
			require.Equal(t, tt.reason == docsbot.BackupReasonUnavailable,
				strings.Contains(last(sent.editMarkups), "d:rsm:"+string(repo.Docs[id].StatusMessageID)), "the live status with its retry")
		})
	}
}

// A stale button about a lost record keeps the way back to the list.
func TestCopy_staleButtonKeepsTheWayBack(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	doc := seedPassport(repo, "00000000-0000-4000-8000-000000000001", "u1")
	b.ProcessUpdate(ctx, dataCallback("d:oc:"+string(doc.ID)+":l:auto:2"))
	card, markup := last(sent.edits), last(sent.editMarkups)

	b.ProcessUpdate(ctx, dataCallback("d:cp:"+string(doc.ID)))

	require.Equal(t, card, last(sent.edits))
	require.Contains(t, card, "<b>00000000-0000-4000-8000-000000000001</b>", "a title is shown as it is")
	require.Equal(t, markup, last(sent.editMarkups))
	require.Contains(t, markup, "d:lc:auto:2")
}
