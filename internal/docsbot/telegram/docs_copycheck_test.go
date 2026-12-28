package telegram_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// checkCloud answers FileExists per remote id: errs first, then present
// unless gone. With block set, a lookup signals started and waits for its
// context to end.
type checkCloud struct {
	docsbottest.FakeStorage
	gone    map[string]bool
	errs    map[string]error
	block   bool
	started chan struct{}
}

func (c *checkCloud) FileExists(ctx context.Context, _ docsbot.UserID, p docsbot.Placement) (bool, error) {
	if c.block {
		c.started <- struct{}{}
		<-ctx.Done()
		return false, ctx.Err()
	}
	if err := c.errs[p.RemoteID]; err != nil {
		return false, err
	}
	return !c.gone[p.RemoteID], nil
}

// checkBot is a bot over cloud with n of the user's copies r0..r<n-1> in Google Drive.
func checkBot(t *testing.T, cloud *checkCloud, n int) (*bot.Bot, *capture, context.Context, []docsbot.Document) {
	t.Helper()
	cloud.IsConnected = true
	b, sent, repo := newBotClouds(t, slog.New(slog.DiscardHandler), docsbottest.Google(cloud))
	docs := make([]docsbot.Document, 0, n)
	for i := range n {
		docs = append(docs, repo.Seed(docsbot.Document{
			ID:     docsbot.DocumentID(fmt.Sprintf("00000000-0000-4000-8000-%012d", i+1)), // the cursor button takes UUIDs only
			UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindDocument, Category: docsbot.CatOther,
			Title: fmt.Sprintf("Документ %d", i), TgFileID: fmt.Sprintf("f%d", i), TgFileUniqueID: fmt.Sprintf("u%d", i),
			BackupStatus: docsbot.BackupBackedUp, RemoteID: fmt.Sprintf("r%d", i), SyncStatus: docsbot.SyncOK,
		}))
	}
	return b, sent, tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), docs
}

// buttonData is the callback data of the button labelled text in markup, "" if none.
func buttonData(t *testing.T, markup, text string) string {
	t.Helper()
	var kb models.InlineKeyboardMarkup
	require.NoError(t, json.Unmarshal([]byte(markup), &kb))
	for _, row := range kb.InlineKeyboard {
		for _, btn := range row {
			if btn.Text == text {
				return btn.CallbackData + btn.URL
			}
		}
	}
	return ""
}

func last(s []string) string { return s[len(s)-1] }

func TestCheckCopies_rendersExactCounts(t *testing.T) {
	b, sent, ctx, docs := checkBot(t, &checkCloud{gone: map[string]bool{"r1": true}}, 3)

	b.ProcessUpdate(ctx, dataCallback("d:st:c"))
	require.Equal(t, "d:ck", buttonData(t, last(sent.editMarkups), telegram.BtnCheckCopies), "the cloud section offers the check")
	sent.edits = nil
	b.ProcessUpdate(ctx, dataCallback("d:ck"))

	edits := sent.snapshot(&sent.edits)
	require.Len(t, edits, 2)
	edits[1] = telegram.Glyphs(edits[1])
	require.Equal(t, "🔍 "+telegram.TextCheckRunning, telegram.Glyphs(edits[0]))
	require.Regexp(t, `^🔍 <b>Проверил 3 копии на Google Диске в \d\d:\d\d</b>\n• На месте — 2\n• Нет в облаке — 1\n\n`+telegram.TextCheckAllDone, edits[1])
	require.NotContains(t, edits[1], "Не удалось проверить")
	require.Contains(t, edits[1], "Это проверка на момент нажатия.")

	// The missing document's button opens its card, which offers the re-upload.
	missing := "d:oc:" + string(docs[1].ID)
	require.Equal(t, missing, buttonData(t, last(sent.editMarkups), "Документ 1"))
	require.Equal(t, []string{"⚠️ Документ 1", telegram.BtnToCloud}, telegram.Labels(t, last(sent.editMarkups)), "marked as in the lists")
	b.ProcessUpdate(ctx, dataCallback(missing))
	require.Contains(t, last(sent.edits), fmt.Sprintf(telegram.TextStorageMissing, telegram.CloudGoogleLoc))
	require.NotEmpty(t, buttonData(t, last(sent.editMarkups), telegram.BtnReupload))
}

// Separate copies on Yandex Disk are never checked: the section does not offer
// it, and a button of an older message says there is nothing to check.
func TestCheckCopies_nothingItCanVerify(t *testing.T) {
	cloud := &checkCloud{}
	cloud.IsConnected = true
	b, sent, repo := newBotClouds(t, slog.New(slog.DiscardHandler), docsbot.Storages{docsbot.ProviderYandex: cloud})
	repo.Chosen = docsbot.ProviderYandex
	repo.Seed(docsbot.Document{
		UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Category: docsbot.CatOther, Title: "Полис", SyncStatus: docsbot.SyncOK,
		BackupStatus: docsbot.BackupFailed, BackupReason: docsbot.BackupReasonIndependent, BackupProvider: docsbot.ProviderYandex, RemoteID: "r0",
	})
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

	b.ProcessUpdate(ctx, dataCallback("d:st:c"))
	require.Empty(t, buttonData(t, last(sent.editMarkups), telegram.BtnCheckCopies))

	b.ProcessUpdate(ctx, dataCallback("d:ck"))
	require.Equal(t, "🔍 Копий на Яндекс Диске для проверки нет.", telegram.Glyphs(last(sent.edits)))
	require.Equal(t, "d:st:c", buttonData(t, last(sent.editMarkups), telegram.BtnToCloud))
}

func TestCheckCopies_moreContinuesFromTheCursor(t *testing.T) {
	b, sent, ctx, _ := checkBot(t, &checkCloud{}, 7)

	b.ProcessUpdate(ctx, dataCallback("d:ck"))
	require.Contains(t, last(sent.edits), "<b>Проверил 5 копий")
	require.Contains(t, last(sent.edits), "Осталось проверить: 2 из 7.")
	more := buttonData(t, last(sent.editMarkups), fmt.Sprintf(telegram.BtnCheckMore, 2))
	require.Contains(t, more, ":google:")
	require.LessOrEqual(t, len(more), 64)

	b.ProcessUpdate(ctx, dataCallback(more))
	require.Contains(t, last(sent.edits), "<b>Проверил 2 копии")
	require.Contains(t, last(sent.edits), "• На месте — 2\n\n"+telegram.TextCheckAllDone)
	require.Empty(t, buttonData(t, last(sent.editMarkups), fmt.Sprintf(telegram.BtnCheckMore, 2)))
	require.Equal(t, "d:st:c", buttonData(t, last(sent.editMarkups), telegram.BtnToCloud))
}

// Updates are handled concurrently: a second press while the check runs only
// answers, and «Остановить» ends the running check, which shows what it did.
func TestCheckCopies_stopAndDoublePress(t *testing.T) {
	cloud := &checkCloud{block: true, started: make(chan struct{}, 1)}
	b, sent, ctx, _ := checkBot(t, cloud, 2)
	done := make(chan struct{})
	go func() {
		defer close(done)
		b.ProcessUpdate(ctx, dataCallback("d:ck"))
	}()
	<-cloud.started

	b.ProcessUpdate(ctx, dataCallback("d:ck"))
	require.Contains(t, sent.snapshot(&sent.answers), telegram.ToastCheckRunning)
	b.ProcessUpdate(ctx, dataCallback("d:cks"))
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the check did not stop")
	}

	result := last(sent.snapshot(&sent.edits))
	require.Contains(t, result, telegram.TextCheckInterrupted)
	require.Contains(t, result, "Осталось проверить: 2 из 2.")
	require.NotContains(t, result, "Нет в облаке")
	require.Equal(t, "d:ck", buttonData(t, last(sent.snapshot(&sent.editMarkups)), fmt.Sprintf(telegram.BtnCheckMore, 2)))
	require.Len(t, sent.snapshot(&sent.edits), 2, "the stop press does not draw anything itself")
}

func TestCheckCopies_stopsForTheRightReason(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantText   string
		wantButton string
		wantData   string
	}{
		{"cloud not answering: unknown, not missing, retried from that copy", fmt.Errorf("status 429"), telegram.TextCheckUnknownHint,
			telegram.BtnCheckAgain, "d:ck"},
		{"access revoked: reconnect", docsbot.ErrStorageRevoked, "Я потерял доступ к Google Диску.",
			telegram.BtnReconnect, "https://auth.example/consent"},
		{"connection changed: start over", docsbot.ErrBindingChanged, telegram.TextCheckChanged,
			telegram.BtnCheckRestart, "d:ck"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, ctx, _ := checkBot(t, &checkCloud{errs: map[string]error{"r0": tt.err}}, 2)

			b.ProcessUpdate(ctx, dataCallback("d:ck"))

			result := last(sent.edits)
			require.Contains(t, result, "• Не удалось проверить — 1")
			require.NotContains(t, result, "Нет в облаке")
			require.Contains(t, result, tt.wantText)
			data := buttonData(t, last(sent.editMarkups), tt.wantButton)
			require.NotEmpty(t, data)
			if tt.wantData != "" {
				require.Equal(t, tt.wantData, data)
			}
		})
	}
}

// A cursor that is garbled, foreign or stale never fails the check: it starts
// from the oldest copy, as the plain «Проверить» does.
func TestCheckCopies_garbledCursorStartsOver(t *testing.T) {
	for _, tt := range []struct{ name, data string }{
		{"not a uuid", "d:ck:nope:abc"},
		{"time out of range", "d:ck:00000000-0000-4000-8000-000000000001:zzzzzzzzzzzzzzzz"},
		{"negative time", "d:ck:00000000-0000-4000-8000-000000000001:-5"},
		{"extra argument", "d:ck:00000000-0000-4000-8000-000000000001:abc:def"},
		{"a document that is gone", "d:ck:00000000-0000-4000-8000-0000000000ff:abc"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, ctx, _ := checkBot(t, &checkCloud{}, 2)

			b.ProcessUpdate(ctx, dataCallback(tt.data))

			require.Contains(t, last(sent.edits), "<b>Проверил")
			require.NotContains(t, last(sent.edits), "Осталось")
		})
	}
}

// Titles are user text: the button label is plain text, so HTML and control
// characters in it neither break the screen nor leak into the body.
func TestCheckCopies_missingDocumentTitleIsPlainButtonText(t *testing.T) {
	cloud := &checkCloud{gone: map[string]bool{"r0": true}}
	cloud.IsConnected = true
	b, sent, repo := newBotClouds(t, slog.New(slog.DiscardHandler), docsbottest.Google(cloud))
	title := "<b>Паспорт</b> & <script>\x07 " + strings.Repeat("я", 500)
	repo.Seed(docsbot.Document{
		ID: "00000000-0000-4000-8000-000000000001", UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved,
		Kind: docsbot.KindDocument, Category: docsbot.CatOther, Title: title, TgFileID: "f", TgFileUniqueID: "u",
		BackupStatus: docsbot.BackupBackedUp, RemoteID: "r0", SyncStatus: docsbot.SyncOK,
	})
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

	b.ProcessUpdate(ctx, dataCallback("d:ck"))

	require.Contains(t, last(sent.edits), "• Нет в облаке — 1")
	require.NotContains(t, last(sent.edits), "Паспорт", "the title is not in the body")
	var kb models.InlineKeyboardMarkup
	require.NoError(t, json.Unmarshal([]byte(last(sent.editMarkups)), &kb))
	btn := kb.InlineKeyboard[0][0]
	require.Contains(t, btn.Text, "<b>Паспорт</b>")
	require.LessOrEqual(t, len([]rune(btn.Text)), 64, "a bounded label")
	require.LessOrEqual(t, len(btn.CallbackData), 64)
}
