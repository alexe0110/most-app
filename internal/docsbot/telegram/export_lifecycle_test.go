package telegram_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

func TestDeleteData_forgetsExportCheckpoint(t *testing.T) {
	for _, tt := range []struct {
		name    string
		storage docsbottest.FakeStorage
	}{
		{"deleted", docsbottest.FakeStorage{}},
		{"deleted with incomplete revoke", docsbottest.FakeStorage{RevokeErr: errors.New("google down"), DisconnectErr: errors.New("google down")}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), tt.storage, telegram.WithExportPace(0, 0))
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			seedExport(repo, docsbot.KindDocument, 1, "old", time.Now())
			sent.exportFaults = map[string][]string{"file-old0": {rejectedFile}}
			b.ProcessUpdate(ctx, commandUpdate("export"))
			retry := exportButton(t, sent, "d:exr:")
			b.ProcessUpdate(ctx, dataCallback("d:dd"))
			b.ProcessUpdate(ctx, textUpdate("УДАЛИТЬ"))
			require.True(t, has(sent.texts, "Данные удалены"))
			require.Empty(t, repo.Docs)
			// Re-entry may reuse the same internal user ID.
			seedExport(repo, docsbot.KindDocument, 1, "new", time.Now())
			b.ProcessUpdate(ctx, dataCallback(retry))
			require.Contains(t, sent.texts[len(sent.texts)-1], "Начни заново")
			b.ProcessUpdate(ctx, exportResumeUpdate())
			require.Contains(t, sent.texts[len(sent.texts)-1], "Начни заново")
			require.Equal(t, []string{"file-old0"}, sent.exportAttempts)
			b.ProcessUpdate(ctx, commandUpdate("export"))
			require.Equal(t, []string{"file-old0", "file-new0"}, sent.exportAttempts)
		})
	}
}

func TestDeleteData_runningExportCannotRepublishCheckpoint(t *testing.T) {
	b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithExportPace(time.Hour, time.Hour))
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	exportCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	base := time.Now()
	seedExport(repo, docsbot.KindDocument, 1, "a", base)
	seedExport(repo, docsbot.KindPhoto, 1, "b", base.Add(time.Minute))
	done := make(chan struct{})
	go func() {
		defer close(done)
		b.ProcessUpdate(exportCtx, commandUpdate("export"))
	}()
	require.Eventually(t, func() bool { return len(sent.snapshot(&sent.files)) == 1 }, 5*time.Second, time.Millisecond)
	b.ProcessUpdate(ctx, dataCallback("d:dd"))
	b.ProcessUpdate(ctx, textUpdate("УДАЛИТЬ"))
	require.True(t, has(sent.snapshot(&sent.texts), "Данные удалены"))
	require.Empty(t, repo.Docs)
	// A new claim is still refused until the invalidated handler exits.
	b.ProcessUpdate(ctx, commandUpdate("export"))
	require.True(t, has(sent.snapshot(&sent.texts), "подожди, пока закончу"))
	cancel()
	<-done
	require.False(t, has(sent.snapshot(&sent.texts), "Экспорт приостановлен"))
	b.ProcessUpdate(ctx, exportResumeUpdate())
	require.Contains(t, sent.texts[len(sent.texts)-1], "Начни заново")
	require.Equal(t, []string{"file-a0"}, sent.exportAttempts)
}
