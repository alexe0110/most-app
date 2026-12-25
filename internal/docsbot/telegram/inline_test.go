package telegram_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

func inlineUpdate(query string) *models.Update {
	return &models.Update{InlineQuery: &models.InlineQuery{
		ID: "iq1", From: &models.User{ID: 100}, Query: query,
	}}
}

// inlineOn turns inline mode on for the test user: it is off until they do.
func inlineOn(repo *docsbottest.FakeRepo) {
	repo.InlineOn = map[docsbot.UserID]bool{docsbottest.TestUserID: true}
}

type inlineResultJSON struct {
	Type           string `json:"type"`
	ID             string `json:"id"`
	Title          string `json:"title"`
	Description    string `json:"description"`
	Caption        string `json:"caption"`
	PhotoFileID    string `json:"photo_file_id"`
	DocumentFileID string `json:"document_file_id"`
}

func decodeResults(t *testing.T, raw string) []inlineResultJSON {
	t.Helper()
	var out []inlineResultJSON
	require.NoError(t, json.Unmarshal([]byte(raw), &out))
	return out
}

func TestInline_ownDocuments(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	photo := repo.Seed(docsbot.Document{
		UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindPhoto, Category: docsbot.CatPassport,
		Title: "Паспорт", TgFileID: "photo-file", FileSize: 2048,
	})
	pdf := repo.Seed(docsbot.Document{
		UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindDocument, Category: docsbot.CatCertificates,
		Title: "Справка", TgFileID: "doc-file", MIME: "application/pdf",
	})
	repo.Seed(docsbot.Document{UserID: "other", Status: docsbot.StatusSaved, Kind: docsbot.KindDocument, Title: "Чужой", TgFileID: "foreign"})
	inlineOn(repo)

	b.ProcessUpdate(ctx, inlineUpdate(""))

	require.Len(t, sent.inlines, 1)
	form := sent.inlines[0]
	require.Equal(t, "iq1", form.Get("inline_query_id"))
	require.Equal(t, "true", form.Get("is_personal"))
	require.Equal(t, "5", form.Get("cache_time"))
	require.Empty(t, form.Get("next_offset"))
	require.Empty(t, form.Get("button"))

	res := decodeResults(t, form.Get("results"))
	require.Len(t, res, 2)
	byID := map[string]inlineResultJSON{}
	for _, r := range res {
		byID[r.ID] = r
	}
	require.Equal(t, "photo", byID[string(photo.ID)].Type)
	require.Equal(t, "photo-file", byID[string(photo.ID)].PhotoFileID)
	require.Equal(t, "Паспорт", byID[string(photo.ID)].Title)
	require.Equal(t, "Паспорт и ID · Фото · 2\u00a0КБ", byID[string(photo.ID)].Description)
	require.Equal(t, "document", byID[string(pdf.ID)].Type)
	require.Equal(t, "doc-file", byID[string(pdf.ID)].DocumentFileID)
	require.Equal(t, "Справки · PDF", byID[string(pdf.ID)].Description)
	for _, r := range res {
		require.Empty(t, r.Caption)
	}
}

// Inline results show in other chats: full titles, equal ones left as they are,
// and no icon, whatever the state of the cloud copy.
func TestInline_resultsArePlain(t *testing.T) {
	long := strings.Repeat("Договор ", 12)
	want := `[{"type":"photo","id":"p","photo_file_id":"f-p","title":"Полис","description":"Страховки · Фото · 2` + "\u00a0" + `КБ"},` +
		`{"type":"document","id":"d","title":"Полис","document_file_id":"f-d","description":"Страховки · PDF"},` +
		`{"type":"document","id":"h","title":"\u003cb\u003eПолис\u003c/b\u003e \u0026 Ко","document_file_id":"f-h","description":"Входящие"},` +
		`{"type":"document","id":"l","title":"Полис ` + long + `","document_file_id":"f-l","description":"Другое"}]`
	for _, custom := range []bool{true, false} {
		t.Run(fmt.Sprintf("custom emoji %t", custom), func(t *testing.T) {
			b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true}, telegram.WithCustomEmoji(custom))
			now := time.Now()
			for i, doc := range []docsbot.Document{
				{ID: "p", Kind: docsbot.KindPhoto, Category: docsbot.CatInsurance, Title: "Полис", FileSize: 2048, BackupStatus: docsbot.BackupFailed},
				{ID: "d", Kind: docsbot.KindDocument, Category: docsbot.CatInsurance, Title: "Полис", MIME: "application/pdf",
					BackupStatus: docsbot.BackupBackedUp, RemoteID: "r", SyncStatus: docsbot.SyncMissing},
				{ID: "h", Kind: docsbot.KindDocument, Category: docsbot.CatInbox, Title: "<b>Полис</b> & Ко"},
				{ID: "l", Kind: docsbot.KindDocument, Category: docsbot.CatOther, Title: "Полис " + long},
			} {
				doc.UserID, doc.Status, doc.TgFileID = docsbottest.TestUserID, docsbot.StatusSaved, "f-"+string(doc.ID)
				doc.CreatedAt = now.Add(-time.Duration(i) * time.Minute) // the order of the results
				repo.Seed(doc)
			}
			inlineOn(repo)

			b.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), inlineUpdate(""))

			require.Len(t, sent.inlines, 1)
			require.Equal(t, want, sent.inlines[0].Get("results"))
		})
	}
}

func TestInline_nextOffset(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	for range 21 {
		repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindDocument, Title: "d", TgFileID: "f"})
	}
	inlineOn(repo)

	b.ProcessUpdate(ctx, inlineUpdate("d"))

	require.Len(t, decodeResults(t, sent.inlines[0].Get("results")), 20)
	next := sent.inlines[0].Get("next_offset")
	require.True(t, strings.HasPrefix(next, "20."), next)

	second := inlineUpdate("d")
	second.InlineQuery.Offset = next
	b.ProcessUpdate(ctx, second)

	require.Len(t, decodeResults(t, sent.inlines[1].Get("results")), 1)
	require.Empty(t, sent.inlines[1].Get("next_offset"))
}

// An offset Telegram sends back for another query, or one we never issued,
// answers with the first page instead of skipping documents or failing.
func TestInline_staleOffsetStartsFromTheTop(t *testing.T) {
	tests := []struct {
		name   string
		offset func(next string) string
	}{
		{"offset of another query", func(next string) string { return next }},
		{"bare number", func(string) string { return "20" }},
		{"garbage", func(string) string { return "zz.zz" }},
		{"negative", func(next string) string { return "-" + next }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBot(t)
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			for range 21 {
				repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindDocument, Title: "doc", TgFileID: "f"})
			}
			inlineOn(repo)
			b.ProcessUpdate(ctx, inlineUpdate("do")) // issues an offset for «do»

			u := inlineUpdate("doc")
			u.InlineQuery.Offset = tt.offset(sent.inlines[0].Get("next_offset"))
			b.ProcessUpdate(ctx, u)

			require.Len(t, sent.inlines, 2)
			require.Len(t, decodeResults(t, sent.inlines[1].Get("results")), 20, "the first page again")
			require.NotEmpty(t, sent.inlines[1].Get("next_offset"))
			require.Empty(t, sent.inlines[1].Get("button"))
		})
	}
}

func TestInline_buttons(t *testing.T) {
	tests := []struct {
		name       string
		ctxUser    bool
		seed       bool
		disabled   bool
		wantButton string
	}{
		{"unknown user", false, false, false, "Открыть Most Files"},
		{"no documents", true, false, false, "Добавить документ"},
		{"disabled: the button leads to the switch", true, true, true, "Включить в настройках"},
		{"has documents", true, true, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBot(t)
			ctx := t.Context()
			if tt.ctxUser {
				ctx = tg.ContextWithUserID(ctx, docsbottest.TestUserID)
			}
			if tt.seed {
				repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindDocument, Title: "d", TgFileID: "f"})
			}
			if !tt.disabled {
				inlineOn(repo)
			}

			b.ProcessUpdate(ctx, inlineUpdate(""))

			require.Len(t, sent.inlines, 1)
			raw := sent.inlines[0].Get("button")
			if tt.wantButton == "" {
				require.Empty(t, raw)
				return
			}
			var btn struct {
				Text           string `json:"text"`
				StartParameter string `json:"start_parameter"`
			}
			require.NoError(t, json.Unmarshal([]byte(raw), &btn))
			require.Equal(t, tt.wantButton, btn.Text)
			require.Equal(t, "inline", btn.StartParameter)
			if !tt.seed || tt.disabled {
				require.JSONEq(t, "[]", sent.inlines[0].Get("results"))
			}
		})
	}
}

func TestInline_logsNoContent(t *testing.T) {
	var buf bytes.Buffer
	b, _, repo := newBotWithLog(t, slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Title: "СекретныйТитул", TgFileID: "secret-file-id"})
	inlineOn(repo)

	b.ProcessUpdate(ctx, inlineUpdate("СекретныйЗапрос"))

	require.Contains(t, buf.String(), "inline answered")
	require.NotContains(t, buf.String(), "СекретныйТитул")
	require.NotContains(t, buf.String(), "СекретныйЗапрос")
	require.NotContains(t, buf.String(), "secret-file-id")
}

func TestInline_chosenResultRecordsInlineSent(t *testing.T) {
	chosen := &models.Update{ChosenInlineResult: &models.ChosenInlineResult{
		ResultID: "doc-secret-id", From: models.User{ID: 100}, Query: "СекретныйЗапрос",
	}}

	tests := []struct {
		name      string
		ctx       func(t *testing.T) context.Context
		eventsErr error
		want      []docsbot.Event
	}{
		{"known user", func(t *testing.T) context.Context {
			return tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
		}, nil, []docsbot.Event{{User: docsbottest.TestUserID, Name: docsbot.EventInlineSent}}},
		{"stranger is not counted", func(t *testing.T) context.Context { return t.Context() }, nil, nil},
		{"write failure is absorbed", func(t *testing.T) context.Context {
			return tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
		}, errors.New("db down"), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBot(t)
			repo.EventsErr = tt.eventsErr

			b.ProcessUpdate(tt.ctx(t), chosen)

			require.Equal(t, tt.want, repo.Events, "no query text or result id in the event")
			require.Empty(t, sent.texts, "nothing is sent to the chat")
		})
	}
}

func TestSettings_inlineToggle(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

	b.ProcessUpdate(ctx, commandUpdate("settings"))
	require.True(t, has(sent.markups, telegram.BtnInlineOff), "off for a new user: markups %q", sent.markups)
	require.True(t, has(sent.markups, "d:inl:1"), "markups %q", sent.markups)

	b.ProcessUpdate(ctx, dataCallback("d:inl:1"))
	require.True(t, repo.InlineOn[docsbottest.TestUserID])
	require.True(t, has(sent.editMarkups, telegram.BtnInlineOn), "edits %q", sent.editMarkups)
	require.True(t, has(sent.editMarkups, "d:inl:0"), "edits %q", sent.editMarkups)
	require.Equal(t, []int{7}, sent.editIDs, "settings message is edited in place")

	b.ProcessUpdate(ctx, dataCallback("d:inl:0"))
	require.False(t, repo.InlineOn[docsbottest.TestUserID])
	require.True(t, has(sent.editMarkups, telegram.BtnInlineOff))
}

func TestStart_inlinePayload(t *testing.T) {
	start := func(text string) *models.Update {
		u := textUpdate(text)
		u.Message.Entities = []models.MessageEntity{{Type: models.MessageEntityTypeBotCommand, Offset: 0, Length: len("/start")}}
		return u
	}

	t.Run("enabled: normal start", func(t *testing.T) {
		b, sent, repo := newBot(t)
		inlineOn(repo)
		b.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), start("/start inline"))
		require.True(t, has(sent.texts, "Привет! Я Most Files"), "sent %q", sent.texts)
		require.False(t, has(sent.texts, "Облако:"), "sent %q", sent.texts)
	})

	t.Run("disabled by default: settings screen", func(t *testing.T) {
		b, sent, _ := newBot(t)
		b.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), start("/start inline"))
		require.True(t, has(sent.texts, "Google Диск: нет доступа"), "sent %q", sent.texts)
		require.True(t, has(sent.markups, telegram.BtnInlineOff), "markups %q", sent.markups)
	})

	t.Run("plain start unaffected when disabled", func(t *testing.T) {
		b, sent, _ := newBot(t)
		b.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), start("/start"))
		require.True(t, has(sent.texts, "Привет! Я Most Files"), "sent %q", sent.texts)
	})
}

func TestInline_disabledUserWithDocumentsGetsNothing(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindDocument, Title: "d", TgFileID: "f"})
	repo.InlineOn = map[docsbot.UserID]bool{docsbottest.TestUserID: false}

	b.ProcessUpdate(ctx, inlineUpdate("d"))

	require.Len(t, sent.inlines, 1)
	require.JSONEq(t, "[]", sent.inlines[0].Get("results"))
	require.Empty(t, sent.inlines[0].Get("next_offset"))
}

func TestSettings_inlineToggleStale(t *testing.T) {
	t.Run("repeated tap is idempotent", func(t *testing.T) {
		b, _, repo := newBot(t)
		ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
		b.ProcessUpdate(ctx, dataCallback("d:inl:1"))
		b.ProcessUpdate(ctx, dataCallback("d:inl:1"))
		require.True(t, repo.InlineOn[docsbottest.TestUserID])
	})

	t.Run("inaccessible message changes nothing", func(t *testing.T) {
		b, _, repo := newBot(t)
		ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
		u := dataCallback("d:inl:1")
		u.CallbackQuery.Message = models.MaybeInaccessibleMessage{
			Type:                models.MaybeInaccessibleMessageTypeInaccessibleMessage,
			InaccessibleMessage: &models.InaccessibleMessage{Chat: models.Chat{ID: 100, Type: models.ChatTypePrivate}},
		}
		b.ProcessUpdate(ctx, u)
		require.False(t, repo.InlineOn[docsbottest.TestUserID])
	})

	t.Run("malformed payload does not panic", func(t *testing.T) {
		b, sent, repo := newBot(t)
		ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
		for _, data := range []string{"d:inl", "d:inl:x", "d:inl:"} {
			require.NotPanics(t, func() { b.ProcessUpdate(ctx, dataCallback(data)) })
		}
		require.False(t, repo.InlineOn[docsbottest.TestUserID], "state unchanged")
		require.Empty(t, sent.edits, "nothing redrawn")
		require.Len(t, sent.answers, 3, "every tap is answered")
	})
}

func TestInline_serviceErrorStillAnswers(t *testing.T) {
	b, sent, repo := newBot(t)
	repo.InlineErr = errors.New("db down")
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

	b.ProcessUpdate(ctx, inlineUpdate("q"))

	require.Len(t, sent.inlines, 1)
	require.JSONEq(t, "[]", sent.inlines[0].Get("results"))
	require.Empty(t, sent.inlines[0].Get("button"))
}
