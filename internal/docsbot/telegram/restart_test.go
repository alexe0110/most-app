package telegram_test

import (
	"fmt"
	"log/slog"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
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

	// origins are lost: the card opens and goes back to the catalog.
	b.ProcessUpdate(ctx, dataCallback("d:dn:"+id))
	require.Contains(t, sent.edits[len(sent.edits)-1], "🗂 ")

	// searches are lost: "back to search" falls back to the catalog.
	b.ProcessUpdate(ctx, dataCallback("d:sb"))
	require.Contains(t, sent.edits[len(sent.edits)-1], "Твои документы")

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
	require.Contains(t, sent.edits[len(sent.edits)-1], "⏰ Напомню ")

	// the copy check died with the old process: its «Остановить» shows the
	// settings again, and a new check is not refused as already running.
	b.ProcessUpdate(ctx, dataCallback("d:cks"))
	require.Contains(t, sent.edits[len(sent.edits)-1], fmt.Sprintf(telegram.TextSettingsTotal, 1))
	b.ProcessUpdate(ctx, dataCallback("d:ck"))
	require.NotContains(t, sent.answers, telegram.ToastCheckRunning)
	require.Contains(t, sent.edits[len(sent.edits)-1], telegram.TextCheckNotConnected)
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

// The Notifier's throttle and reconnect debounce are lost on restart: the new
// process edits the status message at once and prompts to reconnect again. One
// extra edit or prompt is harmless.
func TestRestart_notifierForgetsThrottleAndDebounce(t *testing.T) {
	e := newNotifierEnv(t)
	_, docs := e.batch(t, docsbot.BackupUploading, docsbot.BackupUploading)
	require.NoError(t, e.n.UploadOutcome(t.Context(), docsbottest.TestUserID, docs[0].ID))
	require.NoError(t, e.n.Reconnect(t.Context(), docsbottest.TestUserID))

	restarted := telegram.NewNotifier(e.bot, chatLookup{}, docsbottest.FakeAuth{}, e.svc, slog.New(slog.DiscardHandler))
	start := time.Now()
	require.NoError(t, restarted.UploadOutcome(t.Context(), docsbottest.TestUserID, docs[1].ID))
	require.NoError(t, restarted.Reconnect(t.Context(), docsbottest.TestUserID))

	require.Less(t, time.Since(start), 500*time.Millisecond, "the edit is not throttled")
	require.Len(t, e.api.callsOf("editMessageText"), 2)
	require.Len(t, e.api.callsOf("sendMessage"), 2, "the reconnect prompt is sent again")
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
