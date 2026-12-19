package telegram_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// scriptExport records the requested file IDs, even for failed and ambiguous
// requests, and optionally supplies an exact response body for that request.
func (c *capture) scriptExport(w http.ResponseWriter, r *http.Request) bool {
	method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	var ids []string
	switch method {
	case "sendPhoto", "sendDocument":
		field := "document"
		if method == "sendPhoto" {
			field = "photo"
		}
		ids = []string{r.FormValue(field)}
	case "sendMediaGroup":
		var media []struct{ Media string }
		if json.Unmarshal([]byte(r.FormValue("media")), &media) != nil {
			return false
		}
		for _, item := range media {
			ids = append(ids, item.Media)
		}
	case "editMessageReplyMarkup":
		if c.markupDown {
			_, _ = io.WriteString(w, `{"ok":false,"error_code":400,"description":"Bad Request: message can't be edited"}`)
			return true
		}
	case "sendMessage":
		if c.summaryDown && strings.HasPrefix(r.FormValue("text"), "Экспорт приостановлен") {
			_, _ = io.WriteString(w, `{"ok":false,"error_code":400,"description":"Bad Request: message rejected"}`)
			return true
		}
	}
	if len(ids) == 0 {
		return false
	}
	key := strings.Join(ids, ",")
	c.mu.Lock()
	c.exportAttempts = append(c.exportAttempts, key)
	replies := c.exportFaults[key]
	if len(replies) > 0 {
		c.exportFaults[key] = replies[1:]
	}
	c.mu.Unlock()
	if len(replies) == 0 {
		return false
	}
	if replies[0] == "wait for timeout" {
		<-r.Context().Done()
		return true
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, replies[0])
	return true
}

const rejectedFile = `{"ok":false,"error_code":400,"description":"Bad Request: wrong file identifier"}`

func exportButton(t *testing.T, sent *capture, action string) string {
	t.Helper()
	for i := len(sent.markups) - 1; i >= 0; i-- {
		if sent.markups[i] == "" {
			continue
		}
		var kb models.InlineKeyboardMarkup
		require.NoError(t, json.Unmarshal([]byte(sent.markups[i]), &kb))
		for _, row := range kb.InlineKeyboard {
			for _, btn := range row {
				if strings.HasPrefix(btn.CallbackData, action) {
					require.LessOrEqual(t, len(btn.CallbackData), 64)
					return btn.CallbackData
				}
			}
		}
	}
	t.Fatalf("missing button %s: %q", action, sent.markups)
	return ""
}

func TestExport_retryFromConfirmedPrefix(t *testing.T) {
	for _, tt := range []struct {
		name, faultKey, response string
		initial, final           []string
	}{
		{"single failure after confirmed file", "file-d0", rejectedFile,
			[]string{"file-p0", "file-d0"}, []string{"file-p0", "file-d0", "file-d0", "file-q0"}},
		{"first file failure", "file-p0", rejectedFile,
			[]string{"file-p0"}, []string{"file-p0", "file-p0", "file-d0", "file-q0"}},
		{"unknown response", "file-d0", `{"ok":true,"result":null}`,
			[]string{"file-p0", "file-d0"}, []string{"file-p0", "file-d0", "file-d0", "file-q0"}},
		{"rate limit above budget", "file-d0", `{"ok":false,"error_code":429,"parameters":{"retry_after":61}}`,
			[]string{"file-p0", "file-d0"}, []string{"file-p0", "file-d0", "file-d0", "file-q0"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithExportPace(0, 0))
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			seedExport(repo, docsbot.KindPhoto, 1, "p", base)
			seedExport(repo, docsbot.KindDocument, 1, "d", base.Add(time.Minute))
			seedExport(repo, docsbot.KindPhoto, 1, "q", base.Add(2*time.Minute))
			sent.exportFaults = map[string][]string{tt.faultKey: {tt.response}}
			sent.markupDown = true
			b.ProcessUpdate(ctx, commandUpdate("export"))
			require.Equal(t, tt.initial, sent.exportAttempts)
			require.Contains(t, sent.texts[len(sent.texts)-1], "Экспорт приостановлен")
			retry := exportButton(t, sent, "d:exr:")
			b.ProcessUpdate(ctx, dataCallback(retry))
			require.Equal(t, tt.final, sent.exportAttempts)
			require.Contains(t, sent.texts[len(sent.texts)-1], "Прислал: 3. Пропущено: 0. Осталось по последней проверке: 0.")
			b.ProcessUpdate(ctx, dataCallback(retry))
			require.Equal(t, tt.final, sent.exportAttempts, "a duplicate tap after failed keyboard edit sends nothing")
		})
	}
}

func TestExport_albumFallbackAndSkip(t *testing.T) {
	b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithExportPace(0, 0))
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	seedExport(repo, docsbot.KindDocument, 3, "d", base)
	sent.exportFaults = map[string][]string{"file-d0,file-d1,file-d2": {rejectedFile}, "file-d1": {rejectedFile}}
	b.ProcessUpdate(ctx, commandUpdate("export"))
	initial := []string{"file-d0,file-d1,file-d2", "file-d0", "file-d1"}
	require.Equal(t, initial, sent.exportAttempts)
	skip := exportButton(t, sent, "d:exs:")
	// A new item appears before the failed one; it must not be skipped.
	seedExport(repo, docsbot.KindPhoto, 1, "new", base.Add(30*time.Second))
	b.ProcessUpdate(ctx, dataCallback(skip))
	require.Equal(t, append(initial, "file-new0", "file-d2"), sent.exportAttempts)
	require.Contains(t, sent.texts[len(sent.texts)-1], "Прислал: 3. Пропущено: 1. Осталось по последней проверке: 0.")
}

func TestExport_unknownAlbumDoesNotFallback(t *testing.T) {
	for _, body := range []string{`malformed`, `{"ok":true,"result":[{"message_id":1}]}`} {
		t.Run(body, func(t *testing.T) {
			b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithExportPace(0, 0))
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			seedExport(repo, docsbot.KindDocument, 3, "d", time.Now())
			album := "file-d0,file-d1,file-d2"
			sent.exportFaults = map[string][]string{album: {body}}
			b.ProcessUpdate(ctx, commandUpdate("export"))
			require.Equal(t, []string{album}, sent.exportAttempts)
			require.Contains(t, sent.texts[len(sent.texts)-1], "могут прийти ещё раз")
			require.NotContains(t, sent.markups[len(sent.markups)-1], "d:exs:")
			b.ProcessUpdate(ctx, dataCallback(exportButton(t, sent, "d:exr:")))
			require.Equal(t, []string{album, album}, sent.exportAttempts)
		})
	}
}

func TestExport_resumeRestoresFailedSummary(t *testing.T) {
	b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithExportPace(0, 0))
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	seedExport(repo, docsbot.KindDocument, 1, "d", time.Now())
	sent.exportFaults = map[string][]string{"file-d0": {rejectedFile}}
	sent.summaryDown = true
	b.ProcessUpdate(ctx, commandUpdate("export"))
	require.Equal(t, []string{"file-d0"}, sent.exportAttempts)
	sent.summaryDown = false
	b.ProcessUpdate(ctx, exportResumeUpdate())
	require.Equal(t, []string{"file-d0"}, sent.exportAttempts)
	b.ProcessUpdate(ctx, dataCallback(exportButton(t, sent, "d:exr:")))
	require.Equal(t, []string{"file-d0", "file-d0"}, sent.exportAttempts)
}

func TestExport_retryLastPageWithEqualTimestamps(t *testing.T) {
	b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithExportPace(0, 0))
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	base := time.Now().Truncate(time.Microsecond)
	for i := 0; i < 51; i++ {
		id := fmt.Sprintf("00000000-0000-4000-8000-%012d", i)
		repo.Seed(docsbot.Document{ID: docsbot.DocumentID(id), UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindDocument, Category: docsbot.CatOther, TgFileID: fmt.Sprintf("file-%d", i), CreatedAt: base})
	}
	b.ProcessUpdate(ctx, commandUpdate("export"))
	more := exportButton(t, sent, "d:exm:")
	sent.exportFaults = map[string][]string{"file-50": {rejectedFile}}
	b.ProcessUpdate(ctx, dataCallback(more))
	require.Len(t, sent.exportAttempts, 6)
	require.Equal(t, "file-50", sent.exportAttempts[5])
	b.ProcessUpdate(ctx, dataCallback(more))
	require.Len(t, sent.exportAttempts, 6)
	b.ProcessUpdate(ctx, dataCallback(exportButton(t, sent, "d:exr:")))
	require.Len(t, sent.exportAttempts, 7)
	require.Equal(t, "file-50", sent.exportAttempts[6])
}

func TestExport_partialTokenIsOwnerScoped(t *testing.T) {
	b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithExportPace(0, 0))
	owner := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	other := tg.ContextWithUserID(t.Context(), "other-user")
	seedExport(repo, docsbot.KindDocument, 1, "d", time.Now())
	sent.exportFaults = map[string][]string{"file-d0": {rejectedFile}}
	b.ProcessUpdate(owner, commandUpdate("export"))
	retry := exportButton(t, sent, "d:exr:")
	b.ProcessUpdate(other, dataCallback(retry))
	require.Equal(t, []string{"file-d0"}, sent.exportAttempts)
	b.ProcessUpdate(owner, dataCallback(retry))
	require.Equal(t, []string{"file-d0", "file-d0"}, sent.exportAttempts)
}

func TestExport_timeoutIsUnconfirmed(t *testing.T) {
	b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithExportPace(0, 0))
	userCtx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	ctx, cancel := context.WithTimeout(userCtx, time.Second)
	defer cancel()
	seedExport(repo, docsbot.KindDocument, 2, "d", time.Now())
	album := "file-d0,file-d1"
	sent.exportFaults = map[string][]string{album: {"wait for timeout"}}
	b.ProcessUpdate(ctx, commandUpdate("export"))
	require.Equal(t, []string{album}, sent.exportAttempts, "no fallback or automatic resend of ambiguous request")
	require.Contains(t, sent.texts[len(sent.texts)-1], "могут прийти ещё раз")
	b.ProcessUpdate(userCtx, dataCallback(exportButton(t, sent, "d:exr:")))
	require.Equal(t, []string{album, album}, sent.exportAttempts)
}

func TestExport_concurrentRetryUsesCheckpointOnce(t *testing.T) {
	b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithExportPace(0, 0))
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	seedExport(repo, docsbot.KindDocument, 1, "d", time.Now())
	sent.exportFaults = map[string][]string{"file-d0": {rejectedFile}}
	b.ProcessUpdate(ctx, commandUpdate("export"))
	retry := exportButton(t, sent, "d:exr:")

	start := make(chan struct{})
	var done sync.WaitGroup
	for range 2 {
		done.Add(1)
		go func() {
			defer done.Done()
			<-start
			b.ProcessUpdate(ctx, dataCallback(retry))
		}()
	}
	close(start)
	done.Wait()
	require.Equal(t, []string{"file-d0", "file-d0"}, sent.snapshot(&sent.exportAttempts))
}

func TestExport_skipEarlierFailureBeforeSelectedDocument(t *testing.T) {
	b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithExportPace(0, 0))
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	base := time.Now()
	seedExport(repo, docsbot.KindDocument, 1, "b", base)
	seedExport(repo, docsbot.KindPhoto, 1, "c", base.Add(time.Minute))
	sent.exportFaults = map[string][]string{"file-b0": {rejectedFile, rejectedFile}, "file-a0": {rejectedFile}}
	b.ProcessUpdate(ctx, commandUpdate("export"))
	skipB := exportButton(t, sent, "d:exs:")
	seedExport(repo, docsbot.KindPhoto, 1, "a", base.Add(-time.Minute))
	b.ProcessUpdate(ctx, dataCallback(skipB))
	require.Equal(t, []string{"file-b0", "file-a0"}, sent.exportAttempts)
	require.Contains(t, sent.texts[len(sent.texts)-1], "Пропущено: 0")
	require.Contains(t, sent.texts[len(sent.texts)-1], "До выбранного для пропуска документа не дошёл")
	skipA := exportButton(t, sent, "d:exs:")
	require.NotEqual(t, skipB, skipA)
	b.ProcessUpdate(ctx, dataCallback(skipA))
	require.Equal(t, []string{"file-b0", "file-a0", "file-b0"}, sent.exportAttempts)
	require.Contains(t, sent.texts[len(sent.texts)-1], "Пропущено: 1")
	skipB = exportButton(t, sent, "d:exs:")
	b.ProcessUpdate(ctx, dataCallback(skipB))
	require.Equal(t, []string{"file-b0", "file-a0", "file-b0", "file-c0"}, sent.exportAttempts)
	require.Contains(t, sent.texts[len(sent.texts)-1], "Прислал: 1. Пропущено: 2. Осталось по последней проверке: 0.")
}

func TestExport_skipDeletedTargetDoesNotCountOrSkipAnother(t *testing.T) {
	b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithExportPace(0, 0))
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	base := time.Now()
	seedExport(repo, docsbot.KindDocument, 1, "a", base)
	seedExport(repo, docsbot.KindPhoto, 1, "b", base.Add(time.Minute))
	sent.exportFaults = map[string][]string{"file-a0": {rejectedFile}}
	b.ProcessUpdate(ctx, commandUpdate("export"))
	skip := exportButton(t, sent, "d:exs:")
	for id, doc := range repo.Docs {
		if doc.TgFileID == "file-a0" {
			delete(repo.Docs, id)
		}
	}
	b.ProcessUpdate(ctx, dataCallback(skip))
	require.Equal(t, []string{"file-a0", "file-b0"}, sent.exportAttempts)
	require.Contains(t, sent.texts[len(sent.texts)-1], "Прислал: 1. Пропущено: 0. Осталось по последней проверке: 0.")
}

func TestExport_ambiguityWarningSurvivesRateLimit(t *testing.T) {
	b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithExportPace(0, 0))
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	seedExport(repo, docsbot.KindDocument, 1, "d", time.Now())
	sent.exportFaults = map[string][]string{"file-d0": {`malformed`, `{"ok":false,"error_code":429,"parameters":{"retry_after":61}}`}}
	b.ProcessUpdate(ctx, commandUpdate("export"))
	require.Contains(t, sent.texts[len(sent.texts)-1], "могут прийти ещё раз")
	b.ProcessUpdate(ctx, dataCallback(exportButton(t, sent, "d:exr:")))
	require.Equal(t, []string{"file-d0", "file-d0"}, sent.exportAttempts)
	require.Contains(t, sent.texts[len(sent.texts)-1], "Telegram ограничил частоту отправки")
	require.Contains(t, sent.texts[len(sent.texts)-1], "могут прийти ещё раз")
	b.ProcessUpdate(ctx, dataCallback(exportButton(t, sent, "d:exr:")))
	require.Equal(t, []string{"file-d0", "file-d0", "file-d0"}, sent.exportAttempts)
}

func TestExport_inaccessibleButtonsRecover(t *testing.T) {
	b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithExportPace(0, 0))
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	seedExport(repo, docsbot.KindDocument, 51, "d", time.Now())
	b.ProcessUpdate(ctx, inaccessible(dataCallback("d:exp")))
	require.Contains(t, sent.texts[len(sent.texts)-1], "Начни заново")
	require.Empty(t, sent.exportAttempts)

	b.ProcessUpdate(ctx, commandUpdate("export"))
	more := exportButton(t, sent, "d:exm:")
	b.ProcessUpdate(ctx, inaccessible(dataCallback(more)))
	require.Len(t, sent.exportAttempts, 6)
	require.Equal(t, "file-d50", sent.exportAttempts[5])
}
