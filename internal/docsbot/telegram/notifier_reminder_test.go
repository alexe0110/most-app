package telegram_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
)

// The reminder names no document, as its preview shows outside the bot; its
// button opens the card. A refused chat is the domain's ErrChatUnreachable,
// so the worker closes the reminder instead of retrying.
func TestNotifier_ExpiryReminder(t *testing.T) {
	tests := []struct {
		name    string
		blocked bool
		wantErr error
	}{
		{"sent", false, nil},
		{"chat refused", true, docsbot.ErrChatUnreachable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newNotifierEnv(t)
			doc := e.repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Title: "Паспорт СЕКРЕТ"})
			e.api.blocked = tt.blocked

			err := e.n.ExpiryReminder(t.Context(), docsbottest.TestUserID, doc.ID)

			require.ErrorIs(t, err, tt.wantErr)
			sends := e.api.callsOf("sendMessage")
			require.Len(t, sends, 1)
			require.Equal(t, telegram.TextReminderDue, sends[0].text)
			require.NotContains(t, sends[0].text, "СЕКРЕТ")
			require.Contains(t, sends[0].markup, telegram.BtnReminderOpenDoc)
			require.Contains(t, sends[0].markup, `"callback_data":"d:oc:`+string(doc.ID)+`"`)
		})
	}
}
