package telegram_test

import (
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
	"github.com/alexe0110/most-app/internal/docsbot/telegram/converter"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// The in-memory stores (renames, searches, origins, sessions) are empty after
// a restart or when another replica takes over intake, which the new owner
// sees the same way. These tests press old buttons against empty stores.

func TestRestart_renameTextWithoutArmedRenameIsASearch(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	doc := seedPassport(repo, "Старое", "u1")

	b.ProcessUpdate(ctx, textUpdateID(9, "Новое имя"))

	require.Equal(t, "Старое", repo.Docs[doc.ID].Title, "title untouched")
	require.Zero(t, sent.deletes, "the message is not deleted")
	require.Len(t, sent.texts, 1, "answered as a search")
}

// The armed date prompt is lost too: the date is searched for, nothing is set.
func TestRestart_expiryDateWithoutArmedPromptIsASearch(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	seedPassport(repo, "Паспорт", "u1")

	b.ProcessUpdate(ctx, textUpdateID(9, "31.12.2030"))

	require.Empty(t, repo.Reminders.Scheduled(), "no reminder")
	require.Zero(t, sent.deletes, "the message is not deleted")
	require.Len(t, sent.texts, 1, "answered as a search")
}

// The prompt for the name of a PDF and the album are lost too. The name is searched for,
// and «Отмена» leaves the button that needs the database only.
func TestRestart_pdfNamePromptIsForgotten(t *testing.T) {
	e := newFeedbackEnv(t, feedbackChat)
	offerAlbum(e, "alb")
	e.send(dataCallback(pdfNameData(e.sent)))
	e.sent.resetDialogs()
	e.sent.edits = nil

	e.send(textUpdateID(56, "Маршрут"))
	require.Contains(t, last(e.texts()), "Ничего не нашёл")
	require.Zero(t, e.sent.deletes, "the message is not deleted")

	e.send(dataCallback(pdfNameCancelData(e.sent)))
	require.Empty(t, e.sent.edits, "the message had no such button: it shows something else")
	e.send(onPicker(dataCallback(pdfNameCancelData(e.sent))))
	require.Equal(t, []string{converter.TextAlbumOld}, e.sent.edits)
	require.Equal(t, []string{converter.BtnAlbumEach}, telegram.Labels(t, last(e.sent.editMarkups)))

	e.send(dataCallback(regexp.MustCompile(`d:gpk:[^"]+`).FindString(last(e.sent.editMarkups))))
	e.send(dataCallback(regexp.MustCompile(`d:ga:[^"]+:work`).FindString(last(e.sent.editMarkups))))
	require.Len(t, e.repo.SavedFor(docsbottest.TestUserID), 2)
}

func TestRestart_plainTextStillSearches(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	seedPassport(repo, "Паспорт", "u1")

	b.ProcessUpdate(ctx, textUpdate("паспорт"))

	require.True(t, has(sent.texts, "Нашёл"), "texts %q", sent.texts)
}

func TestRestart_callbacksWithoutStoreEntries(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	doc := seedPassport(repo, "Паспорт", "u1")
	id := string(doc.ID)

	// origins are lost: the card and «Ещё» still open, only without a way back
	// to the page the card came from.
	b.ProcessUpdate(ctx, dataCallback("d:m:"+id))
	require.Contains(t, last(sent.edits), "Сохранён")
	for _, back := range []string{"d:cb:", "d:rnc:", "d:dn:"} {
		b.ProcessUpdate(ctx, dataCallback(back+id))
		require.Contains(t, last(sent.edits), "<b>Паспорт</b>")
		require.Contains(t, last(sent.editMarkups), telegram.BtnCardMore)
		require.NotContains(t, last(sent.editMarkups), telegram.BtnToList)
	}

	// the copy's screen is all in its button: it opens and leads back without memory.
	yandexCopy(repo, doc.ID, docsbot.BackupReasonManual, "app:/Паспорт и ID/a.pdf")
	b.ProcessUpdate(ctx, dataCallback("d:cp:"+id+":c"))
	require.Contains(t, last(sent.edits), "<code>a.pdf</code>")
	require.Contains(t, last(sent.editMarkups), "d:cb:"+id)

	// searches are lost: "back to search" falls back to the catalog.
	b.ProcessUpdate(ctx, dataCallback("d:sb"))
	require.Contains(t, sent.edits[len(sent.edits)-1], fmt.Sprintf(telegram.TextCatalogTitle, 1))

	// an album picker pressed after restart for an album that no longer exists.
	b.ProcessUpdate(ctx, dataCallback("d:ga:missing:"+string(docsbot.CatPassport)))
	require.Contains(t, sent.edits[len(sent.edits)-1], telegram.TextGone)

	// the delete confirmation was never armed: "yes" on a missing document.
	b.ProcessUpdate(ctx, dataCallback("d:dy:missing"))
	require.True(t, has(sent.edits, telegram.TextGone), "edits %q", sent.edits)

	// the reminder's choice carries the document, the date and the lead: it
	// saves without any memory of the prompt.
	expires := time.Now().AddDate(1, 0, 0).Format("20060102")
	b.ProcessUpdate(ctx, dataCallback("d:rms:"+id+":"+expires+":0"))
	require.Len(t, repo.Reminders.Scheduled(), 1)
	require.Contains(t, sent.edits[len(sent.edits)-1], "Напомню ")

	// the copy check died with the old process: its «Остановить» shows the
	// cloud section again, and a new check is not refused as already running.
	b.ProcessUpdate(ctx, dataCallback("d:cks"))
	require.Contains(t, last(sent.edits), fmt.Sprintf(telegram.TextCloudNoAccess, "к Google Диску"))
	require.Contains(t, last(sent.editMarkups), "d:dca")
	b.ProcessUpdate(ctx, dataCallback("d:ck"))
	require.NotContains(t, sent.answers, telegram.ToastCheckRunning)
	require.Contains(t, sent.edits[len(sent.edits)-1], telegram.TextCheckNotConnected)
}

// The bot no longer knows which card waits for the end of an update, as when the
// worker is another process: nothing is redrawn or sent, and the card tells how
// it went when it is opened again.
func TestRestart_updatingCardIsForgotten(t *testing.T) {
	e := newSyncEnv(t, true)
	e.press("d:sc:", ":auto")

	e.synced(t, docsbot.SyncOK)

	require.Len(t, e.api.callsOf("editMessageText"), 1)
	require.Contains(t, e.lastEdit().text, updatingLine)
	require.Empty(t, e.api.callsOf("sendMessage"))
	e.press("d:m:", "")
	e.press("d:cb:", "")
	require.Contains(t, e.lastEdit().text, inCloudLine)
}

// The bot no longer knows which message shows the settings: its buttons work as
// before, and the first press makes the message known to the OAuth return again.
func TestRestart_settingsMessageIsForgotten(t *testing.T) {
	tests := []struct {
		name  string
		press string // on the settings sent before the restart, then the OAuth return
		want  string // the message redrawn on the return; "" for none
	}{
		{"straight from OAuth", "", ""},
		{"after a press", "d:st:c", "7"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msgs := telegram.NewSettingsMessages()
			if tt.press != "" {
				b, sent, _ := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithSettingsMessages(msgs))
				b.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), dataCallback(tt.press))
				require.Equal(t, []int{7}, sent.editIDs)
			}
			e := newNotifierEnv(t)
			notify := telegram.NotifyConnected(e.bot, chatLookup{}, e.svc, slog.New(slog.DiscardHandler), telegram.WithConnectSettings(msgs, e.svc))

			require.NoError(t, notify(t.Context(), currentNotice("google")))

			require.Len(t, e.api.callsOf("sendMessage"), 1, "the user learns of the connection anyway")
			var redrawn string
			for _, edit := range e.api.callsOf("editMessageText") {
				redrawn += edit.messageID
			}
			require.Equal(t, tt.want, redrawn)
		})
	}
}

func TestRestart_deleteWordWithoutArmedConfirmationIsASearch(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	doc := seedPassport(repo, "Паспорт", "u1")

	b.ProcessUpdate(ctx, textUpdate("УДАЛИТЬ"))

	require.Contains(t, repo.Docs, doc.ID, "nothing is deleted on a lost confirmation")
	require.False(t, has(sent.texts, "Данные удалены"), "texts %q", sent.texts)
}

func TestRestart_feedbackModeIsLost(t *testing.T) {
	e := newFeedbackEnv(t, feedbackChat)
	seedPassport(e.repo, "Паспорт", "u1")
	// The prompt was shown before the restart; the new process knows nothing of it.

	e.send(userMessage(55, "паспорт"))
	e.send(dataCallback("d:fbx"))

	require.Empty(t, e.sent.copies, "the message is not feedback")
	require.True(t, has(e.texts(), "Нашёл"), "it is an ordinary search: %q", e.texts())
	require.Equal(t, []string{telegram.TextFeedbackCanceled}, e.sent.edits, "a stale cancel button still answers")
}

// A second worker shares notification times through the same store.
func TestRestart_notifierSharesThrottleAndDebounce(t *testing.T) {
	e := newNotifierEnv(t)
	_, docs := e.batch(t, docsbot.BackupUploading, docsbot.BackupUploading)
	start := time.Now()
	require.NoError(t, e.n.UploadOutcome(t.Context(), docsbottest.TestUserID, docs[0].ID))
	require.NoError(t, e.n.Reconnect(t.Context(), docsbottest.TestUserID))

	restarted := telegram.NewNotifier(e.bot, e.notifierDeps())
	require.NoError(t, restarted.UploadOutcome(t.Context(), docsbottest.TestUserID, docs[1].ID))
	require.NoError(t, restarted.Reconnect(t.Context(), docsbottest.TestUserID))

	require.GreaterOrEqual(t, time.Since(start), 800*time.Millisecond, "the edit is throttled across processes")
	require.Len(t, e.api.callsOf("editMessageText"), 2)
	require.Len(t, e.api.callsOf("sendMessage"), 1, "the reconnect prompt stays debounced")
}

func TestRestart_exportPartialStateIsLost(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	seedExport(repo, docsbot.KindDocument, 1, "d", time.Now())
	b.ProcessUpdate(ctx, dataCallback("d:exr:0123456789abcdef"))
	b.ProcessUpdate(ctx, exportResumeUpdate())
	require.Empty(t, sent.exportAttempts)
	require.True(t, has(sent.texts, "Начни заново командой /export"))
}

func TestRestart_exportOrdinaryCursorStillWorks(t *testing.T) {
	for _, hasMessage := range []bool{true, false} {
		t.Run(strconv.FormatBool(hasMessage), func(t *testing.T) {
			b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithExportPace(0, 0))
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			base := time.Now().Truncate(time.Microsecond)
			seedExport(repo, docsbot.KindDocument, 2, "d", base)
			for _, doc := range repo.Docs {
				if doc.CreatedAt.Equal(base) {
					u := dataCallback("d:exm:" + string(doc.ID) + ":" + strconv.FormatInt(base.UnixMicro(), 36))
					if !hasMessage {
						u = inaccessible(u)
					}
					b.ProcessUpdate(ctx, u)
					b.ProcessUpdate(ctx, u)
					break
				}
			}
			require.Equal(t, []string{"file-d1"}, sent.exportAttempts)
			if !hasMessage {
				require.Empty(t, sent.markupEdits)
			}
		})
	}
}

func TestRestart_exportInaccessibleStartOffersFreshCommand(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	seedExport(repo, docsbot.KindDocument, 1, "d", time.Now())
	b.ProcessUpdate(ctx, inaccessible(dataCallback("d:exp")))
	require.Empty(t, sent.exportAttempts)
	require.Contains(t, sent.texts[len(sent.texts)-1], "Начни заново командой /export")
}

func TestReacquiredIntakeDoesNotForwardDocumentAfterCancel(t *testing.T) {
	a := newFeedbackEnv(t, feedbackChat)
	b := newFeedbackEnv(t, feedbackChat)
	a.send(commandUpdate("feedback"))
	b.send(dataCallback("d:fbx"))
	require.Equal(t, []string{telegram.TextFeedbackCanceled}, b.sent.edits)

	a.sent.resetDialogs()
	doc := albumDocument("private", "private.pdf")
	doc.Message.MediaGroupID = ""
	a.send(doc)
	require.Empty(t, a.sent.copies)
	require.Len(t, a.repo.Docs, 1)
}
