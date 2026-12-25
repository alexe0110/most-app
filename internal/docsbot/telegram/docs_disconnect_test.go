package telegram_test

import (
	"errors"
	"fmt"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

func TestDisconnect_driveFailureIsShown(t *testing.T) {
	b, sent, _ := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{RevokeErr: errors.New("google down"), DisconnectErr: errors.New("google down")})
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

	b.ProcessUpdate(ctx, dataCallback("d:dc"))

	require.False(t, has(sent.edits, "Отключил Google Диск."), "the integration is still active: %q", sent.edits)
	require.True(t, has(sent.texts, "Что-то пошло не так"), "texts %q", sent.texts)
}

func TestDisconnect_clearsKeyboardWithEmptyArray(t *testing.T) {
	b, sent, _ := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{})
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

	b.ProcessUpdate(ctx, dataCallback("d:dc"))

	require.True(t, has(sent.edits, "Отключил Google Диск."), "edits %q", sent.edits)
	markups := sent.snapshot(&sent.editMarkups)
	require.NotEmpty(t, markups)
	last := markups[len(markups)-1]
	require.Contains(t, last, `"inline_keyboard":[]`, "an empty array clears the keyboard")
	require.NotContains(t, last, `"inline_keyboard":null`, "Telegram rejects a null inline_keyboard")
}

func TestDisconnect_confirmation(t *testing.T) {
	tests := []struct {
		name             string
		taps             []string
		wantDisconnected bool
		wantLastEdit     string // substring of the last edit
		wantLastMarkup   string // substring of the markup of the last edit
	}{
		{"ask shows the question with both answers", []string{"d:dca"}, false, "Отключить Google Диск? Файлы, которые уже там, останутся.", "d:dcn"},
		{"ask offers the confirming button", []string{"d:dca"}, false, "Новые документы будут храниться в Telegram.", `"callback_data":"d:dc"`},
		{"yes disconnects", []string{"d:dca", "d:dc"}, true, "Отключил Google Диск.", `"inline_keyboard":[]`},
		{"cancel brings the cloud section back and keeps the connection", []string{"d:dca", "d:dcn"}, false, fmt.Sprintf(telegram.TextCloudOn, telegram.CloudGoogleNom), "d:dca"},
		{"cancel twice is harmless", []string{"d:dca", "d:dcn", "d:dcn"}, false, fmt.Sprintf(telegram.TextCloudOn, telegram.CloudGoogleNom), "d:dca"},
		{"cancel on a stale button just redraws the section", []string{"d:dcn"}, false, fmt.Sprintf(telegram.TextCloudOn, telegram.CloudGoogleNom), "d:dca"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var disconnected bool
			b, sent, _ := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true, Disconnected: &disconnected})
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

			for _, data := range tt.taps {
				b.ProcessUpdate(ctx, dataCallback(data))
			}

			require.Equal(t, tt.wantDisconnected, disconnected)
			require.Contains(t, sent.edits[len(sent.edits)-1], tt.wantLastEdit)
			require.Contains(t, sent.editMarkups[len(sent.editMarkups)-1], tt.wantLastMarkup)
			require.Empty(t, sent.texts, "the settings message is edited in place")
		})
	}
}

// After a disconnect an old batch status still names the cloud its copies are in.
func TestDisconnect_batchKeepsItsCopies(t *testing.T) {
	b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true})
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	sm, err := repo.Status.Create(ctx, docsbottest.TestUserID, 100, 7, docsbot.StatusBatch)
	require.NoError(t, err)
	doc := docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Category: docsbot.CatOther, Title: "Акт", StatusMessageID: sm.ID}
	doc.BackupStatus, doc.BackupReason = docsbot.BackupFailed, docsbot.BackupReasonQuota
	repo.Seed(doc)
	doc.BackupStatus, doc.BackupReason, doc.BackupProvider, doc.RemoteID = docsbot.BackupBackedUp, "", docsbot.ProviderGoogle, "r1"
	for range 3 {
		repo.Seed(doc)
	}
	b.ProcessUpdate(ctx, dataCallback("d:dc"))
	repo.Chosen = "" // the storage adapter clears it, the fake does not

	b.ProcessUpdate(ctx, dataCallback("d:rsm:"+string(sm.ID)))

	require.Contains(t, last(sent.edits), "<b>На Google Диске — 3 из 4</b>")
	require.NotContains(t, last(sent.edits), "другом облаке")
}

// The button of an old screen when there is no cloud any more: nothing to ask
// about, the section offers to connect one.
func TestDisconnect_noCloudToDisconnect(t *testing.T) {
	b, sent, repo := newBot(t)
	repo.Chosen = ""

	b.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), dataCallback("d:dca"))

	require.Len(t, sent.edits, 1)
	require.Contains(t, sent.edits[0], telegram.TextCloudOff)
	require.Equal(t, []string{"d:cna:google", "d:st"}, buttonDatas(t, sent.editMarkups[0]))
}

func TestDisconnect_confirmationNeedsNoMessage(t *testing.T) {
	for _, data := range []string{"d:dca", "d:dcn"} {
		t.Run(data, func(t *testing.T) {
			var disconnected bool
			b, sent, _ := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true, Disconnected: &disconnected})
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

			b.ProcessUpdate(ctx, inaccessible(dataCallback(data)))

			require.False(t, disconnected)
			require.Empty(t, sent.edits)
			require.Empty(t, sent.texts)
		})
	}
}
