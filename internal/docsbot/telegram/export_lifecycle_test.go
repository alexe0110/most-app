package telegram_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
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

// The documents asked for go first: until they are sent the word deletes nothing,
// and the deletion is offered again.
func TestDeleteData_waitsForTheExport(t *testing.T) {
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

	require.Equal(t, "Сейчас присылаю документы, поэтому ничего не удалил. Когда закончу, нажми кнопку ниже.", last(sent.snapshot(&sent.texts)))
	again := exportButton(t, sent, "d:dd")
	require.Len(t, repo.Docs, 2)
	require.Empty(t, repo.Deleted)

	cancel() // the export stops halfway and leaves its checkpoint
	<-done
	require.Contains(t, last(sent.texts), "Экспорт приостановлен")
	b.ProcessUpdate(ctx, dataCallback(again))
	b.ProcessUpdate(ctx, textUpdate("УДАЛИТЬ"))
	require.True(t, has(sent.texts, "Данные удалены"))
	require.Empty(t, repo.Docs)
	b.ProcessUpdate(ctx, exportResumeUpdate())
	require.Contains(t, last(sent.texts), "Начни заново")
	require.Equal(t, []string{"file-a0"}, sent.exportAttempts)
}

// slowRevoke is a cloud whose revocation, the first step of the deletion, lasts
// until release is closed.
type slowRevoke struct {
	docsbottest.FakeStorage
	started, release chan struct{}
}

func (s slowRevoke) Revoke(context.Context, docsbot.UserID) error {
	close(s.started)
	<-s.release
	return nil
}

// The deletion that began first goes on: an export has nothing to send any more,
// and neither has a second deletion anything to do.
func TestExport_waitsForTheDeletion(t *testing.T) {
	cloud := slowRevoke{started: make(chan struct{}), release: make(chan struct{})}
	b, sent, repo := newBotClouds(t, slog.New(slog.DiscardHandler), docsbottest.Google(cloud), telegram.WithExportPace(0, 0))
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	seedExport(repo, docsbot.KindDocument, 1, "a", time.Now())
	b.ProcessUpdate(ctx, dataCallback("d:dd"))
	done := make(chan struct{})
	go func() {
		defer close(done)
		b.ProcessUpdate(ctx, textUpdate("УДАЛИТЬ"))
	}()
	<-cloud.started

	for name, repeat := range map[string]func(){
		"command":         func() { b.ProcessUpdate(ctx, commandUpdate("export")) },
		"button":          func() { b.ProcessUpdate(ctx, dataCallback("d:exp:s")) },
		"prompt button":   func() { b.ProcessUpdate(ctx, dataCallback("d:exp")) },
		"more":            func() { b.ProcessUpdate(ctx, dataCallback("d:exm:00000000-0000-4000-8000-000000000001:0")) },
		"retry":           func() { b.ProcessUpdate(ctx, dataCallback("d:exr:0123456789abcdef")) },
		"skip":            func() { b.ProcessUpdate(ctx, dataCallback("d:exs:0123456789abcdef")) },
		"resume":          func() { b.ProcessUpdate(ctx, exportResumeUpdate()) },
		"second deletion": func() { b.ProcessUpdate(ctx, dataCallback("d:dd")); b.ProcessUpdate(ctx, textUpdate("УДАЛИТЬ")) },
	} {
		repeat()
		require.Equal(t, "Удаляю твои данные — подожди немного.", last(sent.snapshot(&sent.texts)), name)
	}
	close(cloud.release)
	<-done

	require.Contains(t, last(sent.texts), "Данные удалены")
	require.Equal(t, []docsbot.UserID{docsbottest.TestUserID}, repo.Deleted, "deleted once")
	require.Empty(t, sent.exportAttempts)
	b.ProcessUpdate(ctx, commandUpdate("export"))
	require.Contains(t, last(sent.texts), "сохранённых документов нет", "nothing holds a later export")
}

// However many pages and skips it takes, the counts add up, what was not sent is
// named, and «Готово» comes only when everything was sent.
func TestExport_summary(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	const paused = "\nTelegram не принял документ «Док &lt;%s&gt; &amp; Ко».\n"
	names := func(from, to int) string {
		var b strings.Builder
		for i := from; i <= to; i++ {
			fmt.Fprintf(&b, "\n• Док &lt;%d&gt; &amp; Ко", i)
		}
		return b.String()
	}
	tests := []struct {
		name    string
		n       int
		refused func(i int) bool
		albums  bool // one kind only, so that the documents go out in albums of ten
		want    string
	}{
		{"all sent over three pages", 101, func(int) bool { return false }, false, "Готово — прислал 101 документ."},
		{"one refused", 2, func(i int) bool { return i == 0 }, false,
			"Экспорт завершён.\nПрислал: 1. Пропущено: 1. Осталось по последней проверке: 0.\n\nНе прислал:" + names(0, 0)},
		{"the only document of the last page refused", 51, func(i int) bool { return i == 50 }, false,
			"Экспорт завершён.\nПрислал: 50. Пропущено: 1. Осталось по последней проверке: 0.\n\nНе прислал:" + names(50, 50)},
		{"refused on both pages", 60, func(i int) bool { return i == 3 || i == 55 }, false,
			"Экспорт завершён.\nПрислал: 58. Пропущено: 2. Осталось по последней проверке: 0.\n\nНе прислал:" + names(3, 3) + names(55, 55)},
		{"more refused than are named", 13, func(i int) bool { return i < 12 }, false,
			"Экспорт завершён.\nПрислал: 1. Пропущено: 12. Осталось по последней проверке: 0.\n\nНе прислал:" + names(0, 9) + "\nи ещё 2 документа"},
		{"refused in the first, middle and last album", 25, func(i int) bool { return i == 0 || i == 14 || i == 24 }, true,
			"Экспорт завершён.\nПрислал: 22. Пропущено: 3. Осталось по последней проверке: 0.\n\nНе прислал:" +
				names(0, 0) + names(14, 14) + names(24, 24)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := &lockedBuffer{}
			b, sent, repo := newBotOpts(t, slog.New(slog.NewJSONHandler(logs, nil)), docsbottest.FakeStorage{}, telegram.WithExportPace(0, 0))
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			sent.exportFaults = map[string][]string{}
			for i := range tt.n {
				kind := docsbot.KindDocument
				if i%2 == 1 && !tt.albums { // alternating kinds go out one by one
					kind = docsbot.KindPhoto
				}
				file := fmt.Sprintf("file-%d", i)
				repo.Seed(docsbot.Document{
					ID: docsbot.DocumentID(uuid.NewString()), UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: kind, Category: docsbot.CatOther,
					Title: fmt.Sprintf("Док <%d> & Ко", i), TgFileID: file, TgFileUniqueID: file, CreatedAt: base.Add(time.Duration(i) * time.Minute),
				})
				if tt.refused(i) {
					sent.exportFaults[file] = []string{rejectedFile}
				}
			}
			if tt.albums { // Telegram refuses an album with a bad file as a whole
				for from := 0; from < tt.n; from++ {
					var ids []string
					bad := false
					for i := from; i < min(from+10, tt.n); i++ {
						ids = append(ids, fmt.Sprintf("file-%d", i))
						bad = bad || tt.refused(i)
						if bad && len(ids) > 1 {
							sent.exportFaults[strings.Join(ids, ",")] = []string{rejectedFile, rejectedFile}
						}
					}
				}
			}

			b.ProcessUpdate(ctx, commandUpdate("export"))
			for !strings.HasPrefix(last(sent.texts), "Готово") && !strings.HasPrefix(last(sent.texts), "Экспорт завершён") {
				action := "d:exr:" // what the page left
				switch markup := last(sent.markups); {
				case strings.Contains(markup, "d:exs:"):
					action = "d:exs:"
					require.Contains(t, last(sent.texts), fmt.Sprintf(paused, strings.TrimPrefix(last(sent.exportAttempts), "file-")))
				case strings.Contains(markup, "d:exm:"):
					action = "d:exm:"
				}
				b.ProcessUpdate(ctx, dataCallback(exportButton(t, sent, action)))
			}

			require.Equal(t, tt.want, last(sent.texts))
			require.NotContains(t, logs.String(), "Ко", "titles stay out of the logs")
			b.ProcessUpdate(ctx, exportResumeUpdate())
			require.Equal(t, tt.want, last(sent.texts), "the same summary again")
			attempts := len(sent.exportAttempts)
			for _, old := range []string{
				"d:exr:0123456789abcdef", "d:exs:0123456789abcdef", "d:exm:00000000-0000-4000-8000-000000000001:0",
			} {
				b.ProcessUpdate(ctx, dataCallback(old))
				require.Equal(t, tt.want, last(sent.texts), old)
			}
			require.Len(t, sent.exportAttempts, attempts, "an old button sends no document")
		})
	}
}

// panicOn is a log handler that panics once on the record with the message: the
// way to make a handler panic in the middle of its work.
type panicOn struct {
	slog.Handler
	msg  string
	done *atomic.Bool
}

func (h panicOn) Handle(ctx context.Context, r slog.Record) error {
	if r.Message == h.msg && h.done.CompareAndSwap(false, true) {
		panic("handler failed")
	}
	return h.Handler.Handle(ctx, r)
}

func (h panicOn) Enabled(context.Context, slog.Level) bool { return true }

// An export that panics releases the user's documents: the deletion goes on.
func TestExport_panicReleasesTheClaim(t *testing.T) {
	panicked := &atomic.Bool{}
	log := slog.New(panicOn{Handler: slog.DiscardHandler, msg: "export started", done: panicked})
	b, sent, repo := newBotOpts(t, log, docsbottest.FakeStorage{}, telegram.WithExportPace(0, 0))
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	seedExport(repo, docsbot.KindDocument, 1, "a", time.Now())
	func() {
		defer func() { _ = recover() }() // the recovery middleware is not part of this bot
		b.ProcessUpdate(ctx, commandUpdate("export"))
	}()
	require.True(t, panicked.Load())

	b.ProcessUpdate(ctx, dataCallback("d:dd"))
	b.ProcessUpdate(ctx, textUpdate("УДАЛИТЬ"))

	require.Contains(t, last(sent.texts), "Данные удалены")
	require.Empty(t, repo.Docs)
}
