package telegram_test

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// seedInline saves the documents with inline mode on, the newest first.
func seedInline(repo *docsbottest.FakeRepo, docs ...docsbot.Document) {
	now := time.Now()
	for i, doc := range docs {
		doc.ID = docsbot.DocumentID(fmt.Sprintf("d%d", i))
		doc.UserID, doc.Status, doc.TgFileID = docsbottest.TestUserID, docsbot.StatusSaved, fmt.Sprintf("f%d", i)
		doc.CreatedAt = now.Add(-time.Duration(i) * time.Minute)
		repo.Seed(doc)
	}
	inlineOn(repo)
}

// With the plus a document carries its title as plain text: no parse mode, no entities
// and nothing else about it. A photo is the one of an ordinary answer.
func TestInline_titleUnderDocuments(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	seedInline(repo,
		docsbot.Document{Kind: docsbot.KindPhoto, Category: docsbot.CatInsurance, Title: "Полис", FileSize: 2048},
		docsbot.Document{Kind: docsbot.KindDocument, Category: docsbot.CatInsurance, Title: `<b>"Полис"</b> & _*[Ко]`, MIME: "application/pdf",
			BackupStatus: docsbot.BackupBackedUp, RemoteID: "r", SyncStatus: docsbot.SyncMissing},
		docsbot.Document{Kind: docsbot.KindDocument, Category: docsbot.CatInbox, Title: "Архив", FileSize: 25 << 20},
	)
	const (
		photo  = `{"type":"photo","id":"d0","photo_file_id":"f0","title":"Полис","description":"Страховки · Фото · 2` + "\u00a0" + `КБ"}`
		markup = `\u003cb\u003e\"Полис\"\u003c/b\u003e \u0026 _*[Ко]`
	)

	b.ProcessUpdate(ctx, inlineUpdate("+"))

	require.Equal(t, `[`+photo+`,`+
		`{"type":"document","id":"d1","title":"`+markup+`","document_file_id":"f1","description":"С названием · Страховки · PDF","caption":"`+markup+`"},`+
		`{"type":"document","id":"d2","title":"Архив","document_file_id":"f2","description":"С названием · Входящие · 25,0`+"\u00a0"+`МБ","caption":"Архив"}]`,
		sent.inlines[0].Get("results"))
	b.ProcessUpdate(ctx, inlineUpdate(""))
	require.Contains(t, sent.inlines[1].Get("results"), `[`+photo+`,`)
}

// One plus in front is the request for titles, the rest is the query.
func TestInline_plusInTheQuery(t *testing.T) {
	tests := []struct {
		query  string
		want   []string
		titled bool
	}{
		{"+", []string{"Полис", "Заявка +7", "Рейс 7", "Билет", "Справка"}, true}, // the recent ones
		{" + ", []string{"Полис", "Заявка +7", "Рейс 7", "Билет", "Справка"}, true},
		{"+полис", []string{"Полис"}, true},
		{"+ полис", []string{"Полис"}, true},
		{" +полис", []string{"Полис"}, true},
		{"++7", []string{"Заявка +7"}, true},
		{"+7", []string{"Заявка +7", "Рейс 7"}, true},
		{"полис", []string{"Полис"}, false},
		{"заявка +7", []string{"Заявка +7"}, false},
		{"+нет такого", nil, true},
		// The plus is not counted into the limit of a query, which is cut to 100 runes.
		{"+" + strings.Repeat("ю", docsbot.MaxTitleRunes), []string{strings.Repeat("ю", docsbot.MaxTitleRunes)}, true},
		{"+" + strings.Repeat("ю", docsbot.MaxTitleRunes+50), []string{strings.Repeat("ю", docsbot.MaxTitleRunes)}, true},
	}
	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			b, sent, repo := newBot(t)
			var docs []docsbot.Document
			for _, title := range []string{"Полис", "Заявка +7", "Рейс 7", "Билет", "Справка", "Старое", strings.Repeat("ю", docsbot.MaxTitleRunes)} {
				docs = append(docs, docsbot.Document{Kind: docsbot.KindDocument, Category: docsbot.CatOther, Title: title})
			}
			seedInline(repo, docs...)

			b.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), inlineUpdate(tt.query))

			var titles []string
			for _, r := range decodeResults(t, sent.inlines[0].Get("results")) {
				titles = append(titles, r.Title)
				caption, description := "", "Другое"
				if tt.titled {
					caption, description = r.Title, "С названием · Другое"
				}
				require.Equal(t, []string{caption, description}, []string{r.Caption, r.Description})
			}
			require.Equal(t, tt.want, titles)
			require.Empty(t, sent.inlines[0].Get("button"))
		})
	}
}

// A new title reaches what is sent next, with the file Telegram has had all along: an
// upload would carry no file id, and a download fails here.
func TestInline_titleAfterRename(t *testing.T) {
	var logs bytes.Buffer
	b, sent, repo := newBotWithLog(t, slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})))
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	doc := seedPassport(repo, "Старое", "file")
	inlineOn(repo)

	b.ProcessUpdate(ctx, inlineUpdate("+"))
	b.ProcessUpdate(ctx, dataCallback("d:rn:"+string(doc.ID)))
	b.ProcessUpdate(ctx, textUpdateID(55, "Маршрут"))
	b.ProcessUpdate(ctx, dataCallback("d:snd:"+string(doc.ID)))
	b.ProcessUpdate(ctx, inlineUpdate("маршрут"))
	b.ProcessUpdate(ctx, inlineUpdate("+маршрут"))

	require.Equal(t, []string{"file"}, sent.exportAttempts)
	require.Equal(t, []string{"Маршрут · Паспорт и ID"}, sent.files)
	require.Len(t, sent.inlines, 3)
	require.Equal(t, "Старое", decodeResults(t, sent.inlines[0].Get("results"))[0].Caption)
	for i, caption := range []string{"", "Маршрут"} {
		res := decodeResults(t, sent.inlines[i+1].Get("results"))
		require.Len(t, res, 1)
		require.Equal(t, []string{"file", "Маршрут", caption}, []string{res[0].DocumentFileID, res[0].Title, res[0].Caption})
	}
	stored := repo.Docs[doc.ID]
	require.Equal(t, []string{"Маршрут", "file", "file"}, []string{stored.Title, stored.TgFileID, stored.TgFileUniqueID})
	require.NotContains(t, logs.String(), "unexpected download")
}
