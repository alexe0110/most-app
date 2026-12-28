package telegram_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

func TestIsExport(t *testing.T) {
	tests := []struct {
		name string
		u    *models.Update
		want bool
	}{
		{"command", textUpdate("/export"), true},
		{"command with bot name", textUpdate("/export@most_bot"), true},
		{"export button", dataCallback("d:exp"), true},
		{"export button of the settings", dataCallback("d:exp:s"), true},
		{"retry button", dataCallback("d:exr:token"), true},
		{"skip button", dataCallback("d:exs:token"), true},
		{"resume command", textUpdate("/export resume"), true},
		{"export more button", dataCallback("d:exm:123e4567-e89b-12d3-a456-426614174000:abc"), true},
		{"export more prefix only", dataCallback("d:exm"), false},
		{"export more with arguments of /export", textUpdate("/export@most_bot now"), true},
		{"similar button", dataCallback("d:exmx:123e4567-e89b-12d3-a456-426614174000:abc"), false},
		{"export more of another namespace", dataCallback("x:exm:123e4567-e89b-12d3-a456-426614174000:abc"), false},
		{"other command", textUpdate("/list"), false},
		{"similar command", textUpdate("/exports"), false},
		{"other button", dataCallback("d:del"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, telegram.IsExport(tt.u))
		})
	}
}

func TestExport_rateLimitIsRetriedOnceAndSentIsCounted(t *testing.T) {
	tests := []struct {
		name      string
		limited   int
		down      bool
		wantAlbum int
		wantDone  string
	}{
		{"one 429 is waited out and retried", 1, false, 1, "Готово — прислал 3"},
		{"two 429s: the second is not retried", 2, false, 0, "Экспорт приостановлен"},
		{"rejected album falls back to individual sends", 0, true, 0, "Готово — прислал 3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithExportPace(0, 0))
			sent.mediaLimit, sent.mediaDown = tt.limited, tt.down
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			seedExport(repo, docsbot.KindDocument, 3, "d", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))

			b.ProcessUpdate(ctx, commandUpdate("export"))

			require.Len(t, sent.groups, tt.wantAlbum)
			require.True(t, has(sent.texts, tt.wantDone), "texts %q", sent.texts)
		})
	}
}

func TestExport_buttonIsSpentAndASecondRunIsRefused(t *testing.T) {
	b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithExportPace(time.Hour, time.Hour))
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	seedExport(repo, docsbot.KindPhoto, 1, "p", base)
	seedExport(repo, docsbot.KindDocument, 1, "d", base.Add(time.Hour))

	done := make(chan struct{})
	go func() {
		defer close(done)
		b.ProcessUpdate(runCtx, dataCallbackMsg(9, "d:exp")) // blocks in the pause after the first file
	}()
	require.Eventually(t, func() bool { return len(sent.snapshot(&sent.files)) == 1 }, 5*time.Second, 5*time.Millisecond)

	b.ProcessUpdate(ctx, commandUpdate("export")) // a parallel run
	b.ProcessUpdate(ctx, dataCallbackMsg(9, "d:exp"))
	b.ProcessUpdate(ctx, dataCallbackMsg(9, "d:exm:123e4567-e89b-12d3-a456-426614174000:abc")) // the "more" button of an earlier page
	stop()
	<-done

	require.Len(t, sent.snapshot(&sent.files), 1, "nothing was sent twice")
	refused := 0
	for _, text := range sent.snapshot(&sent.texts) {
		if strings.Contains(text, "подожди, пока закончу") {
			refused++
		}
	}
	require.Equal(t, 3, refused, "the command and both taps are told to wait")
	require.Len(t, sent.snapshot(&sent.markupEdits), 1, "only the tap that started the export spends its button")
}

// seedExport stores n saved documents of one kind, oldest first.
func seedExport(repo *docsbottest.FakeRepo, kind docsbot.Kind, n int, prefix string, base time.Time) {
	for i := range n {
		id := fmt.Sprintf("%s%d", prefix, i)
		repo.Seed(docsbot.Document{
			ID:     docsbot.DocumentID(uuid.NewString()), // the "more" button carries only a UUID
			UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: kind, Category: docsbot.CatOther,
			Title: "Док " + id, TgFileID: "file-" + id, TgFileUniqueID: id, CreatedAt: base.Add(time.Duration(i) * time.Minute),
		})
	}
}

func TestExport_sendsAlbumsByKind(t *testing.T) {
	b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithExportPace(0, 0))
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	seedExport(repo, docsbot.KindPhoto, 12, "p", base)                  // an album of 10, then an album of 2
	seedExport(repo, docsbot.KindDocument, 1, "d", base.Add(time.Hour)) // a lone document
	seedExport(repo, docsbot.KindPhoto, 1, "q", base.Add(2*time.Hour))  // a lone photo

	b.ProcessUpdate(ctx, commandUpdate("export"))

	require.Len(t, sent.groups, 2, "two albums")
	require.Equal(t, 10, strings.Count(sent.groups[0], `"type":"photo"`))
	require.Equal(t, 2, strings.Count(sent.groups[1], `"type":"photo"`))
	require.Contains(t, sent.groups[0], "Док p0 · Другое", "caption: title and category")
	require.Len(t, sent.files, 2, "the lone document and the lone photo are sent as files")
	require.True(t, has(sent.texts, "Присылаю"), "texts %q", sent.texts)
	require.True(t, has(sent.texts, "Готово — прислал 14"), "texts %q", sent.texts)
}

func TestExport_documentAlbum(t *testing.T) {
	b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithExportPace(0, 0))
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	seedExport(repo, docsbot.KindDocument, 3, "d", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))

	b.ProcessUpdate(ctx, dataCallback("d:exp"))

	require.Len(t, sent.groups, 1)
	require.Equal(t, 3, strings.Count(sent.groups[0], `"type":"document"`))
	require.Empty(t, sent.files)
}

func TestExport_empty(t *testing.T) {
	b, sent, _ := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

	b.ProcessUpdate(ctx, commandUpdate("export"))

	require.True(t, has(sent.texts, "нечего присылать"), "texts %q", sent.texts)
	require.Empty(t, sent.groups)
}

func TestExport_commandIsNotInTheMenu(t *testing.T) {
	for _, c := range telegram.Commands() {
		require.NotEqual(t, "export", c.Command)
	}
}

func TestExport_cancelStopsBetweenBatches(t *testing.T) {
	b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithExportPace(time.Hour, time.Hour))
	ctx, cancel := context.WithCancel(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID))
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	seedExport(repo, docsbot.KindPhoto, 1, "p", base)
	seedExport(repo, docsbot.KindDocument, 1, "d", base.Add(time.Hour))
	time.AfterFunc(100*time.Millisecond, cancel)

	b.ProcessUpdate(ctx, commandUpdate("export"))

	require.Len(t, sent.files, 1, "stops before the second batch")
	require.False(t, has(sent.texts, "Готово"), "texts %q", sent.texts)
	require.True(t, has(sent.texts, "Экспорт приостановлен"))
	retry := exportButton(t, sent, "d:exr:")
	b.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), dataCallback(retry))
	require.Equal(t, []string{"file-p0", "file-d0"}, sent.exportAttempts)
}

func TestExport_exactlyTenDocumentsIsOneAlbumAndElevenSplits(t *testing.T) {
	for _, tt := range []struct {
		n          int
		wantGroups int
		wantFiles  int
	}{{10, 1, 0}, {11, 1, 1}} {
		b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithExportPace(0, 0))
		ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
		seedExport(repo, docsbot.KindDocument, tt.n, "d", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))

		b.ProcessUpdate(ctx, commandUpdate("export"))

		require.Len(t, sent.groups, tt.wantGroups, "n=%d", tt.n)
		require.Len(t, sent.files, tt.wantFiles, "n=%d", tt.n)
		require.True(t, has(sent.texts, fmt.Sprintf("прислал %d", tt.n)), "texts %q", sent.texts)
	}
}

func TestExport_spentButtonKeyboardIsClearedWithEmptyArray(t *testing.T) {
	b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithExportPace(0, 0))
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Category: docsbot.CatOther, Title: "a"})

	b.ProcessUpdate(ctx, dataCallback("d:exp"))

	edits := sent.snapshot(&sent.markupEdits)
	require.NotEmpty(t, edits, "the tapped button's keyboard is removed")
	require.Contains(t, edits[0], `"inline_keyboard":[]`, "an empty array clears the keyboard")
	require.NotContains(t, edits[0], `"inline_keyboard":null`, "Telegram rejects a null inline_keyboard")
}

// The data section stays as it is: its button works any number of times, like
// the command, also when Telegram no longer gives the message.
func TestExport_fromSettingsKeepsTheScreen(t *testing.T) {
	b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithExportPace(0, 0))
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	seedExport(repo, docsbot.KindDocument, 1, "d", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	b.ProcessUpdate(ctx, dataCallback("d:st:d"))
	require.Equal(t, []string{"d:exp:s", "d:dd", "d:st"}, buttonDatas(t, sent.editMarkups[0]))

	for _, press := range []*models.Update{dataCallback("d:exp:s"), dataCallback("d:exp:s"), inaccessible(dataCallback("d:exp:s"))} {
		b.ProcessUpdate(ctx, press)
	}

	require.Equal(t, []string{"file-d0", "file-d0", "file-d0"}, sent.exportAttempts)
	require.Empty(t, sent.markupEdits, "the keyboard is not cleared")
	require.Len(t, sent.edits, 1, "the message is not redrawn")

	b.ProcessUpdate(ctx, dataCallback("d:exp")) // the one-time button of the same message
	require.Len(t, sent.exportAttempts, 4, "nor marked as spent")
	require.Len(t, sent.markupEdits, 1)
}

func TestExport_doneTextAgreesWithTheCount(t *testing.T) {
	tests := []struct {
		n    int
		want string
	}{
		{1, "Готово — прислал 1 документ."},
		{2, "Готово — прислал 2 документа."},
		{5, "Готово — прислал 5 документов."},
		{11, "Готово — прислал 11 документов."},
		{21, "Готово — прислал 21 документ."},
		{22, "Готово — прислал 22 документа."},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.n), func(t *testing.T) {
			b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithExportPace(0, 0))
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			seedExport(repo, docsbot.KindDocument, tt.n, "d", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))

			b.ProcessUpdate(ctx, commandUpdate("export"))

			require.Contains(t, sent.texts, tt.want)
		})
	}
}

func TestExport_pages(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name       string
		n          int
		deleteRest bool   // delete what the first page left before the "more" tap
		wantFirst  string // the closing text of /export
		wantButton string // the "more" button, "" for none
		wantMore   string // the closing text after the "more" tap
		wantSecond int    // documents the "more" tap sends
	}{
		{"one page", 3, false, "Готово — прислал 3 документа.", "", "", 0},
		{"exactly one page", 50, false, "Готово — прислал 50 документов.", "", "", 0},
		{"one more than a page", 51, false, "Прислал 50 документов. Осталось ещё 1 — пришлю следующие по кнопке ниже.",
			"Прислать ещё 1", "Готово — прислал 51 документ.", 1},
		{"more than two pages", 120, false, "Прислал 50 документов. Осталось ещё 70 — пришлю следующие по кнопке ниже.",
			"Прислать ещё 50", "Прислал 100 документов. Осталось ещё 20 — пришлю следующие по кнопке ниже.", 50},
		{"the rest was deleted before the tap", 51, true, "Прислал 50 документов. Осталось ещё 1 — пришлю следующие по кнопке ниже.",
			"Прислать ещё 1", "Больше присылать нечего — остальные документы уже удалены.", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithExportPace(0, 0))
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			seedExport(repo, docsbot.KindDocument, tt.n, "d", base)

			b.ProcessUpdate(ctx, commandUpdate("export"))

			last := len(sent.texts) - 1
			require.Equal(t, tt.wantFirst, sent.texts[last])
			require.Equal(t, min(tt.n, 50), exportedCount(sent))
			if tt.wantButton == "" {
				require.NotContains(t, sent.markups[last], "d:exm")
				return
			}
			var kb models.InlineKeyboardMarkup
			require.NoError(t, json.Unmarshal([]byte(sent.markups[last]), &kb))
			more := kb.InlineKeyboard[0][0]
			require.Equal(t, tt.wantButton, more.Text)
			require.Equal(t, "📤 "+tt.wantButton, telegram.Labels(t, sent.markups[last])[0])
			require.LessOrEqual(t, len(more.CallbackData), 64)
			require.True(t, telegram.IsExport(dataCallback(more.CallbackData)), "the next page runs without a handler budget")
			if tt.deleteRest {
				for id, d := range repo.Docs {
					if d.CreatedAt.After(base.Add(49 * time.Minute)) {
						delete(repo.Docs, id)
					}
				}
			}
			sent.groups, sent.files = nil, nil

			b.ProcessUpdate(ctx, dataCallbackMsg(9, more.CallbackData))

			require.Equal(t, tt.wantMore, sent.texts[len(sent.texts)-1])
			require.Equal(t, tt.wantSecond, exportedCount(sent), "the next page starts after the last sent document")
			require.NotEmpty(t, sent.markupEdits, "the tapped button is spent")
		})
	}
}

func TestExport_staleMoreButtonSendsNothing(t *testing.T) {
	b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithExportPace(0, 0))
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	seedExport(repo, docsbot.KindDocument, 3, "d", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))

	b.ProcessUpdate(ctx, dataCallbackMsg(9, "d:exm:doc-1:!!"))

	require.True(t, has(sent.texts, "Начни заново"))
	require.Zero(t, exportedCount(sent))
}

// exportedCount is how many documents went out, in albums and as single files.
func exportedCount(sent *capture) int {
	n := len(sent.files)
	for _, g := range sent.groups {
		n += strings.Count(g, `"type":"document"`) + strings.Count(g, `"type":"photo"`)
	}
	return n
}
