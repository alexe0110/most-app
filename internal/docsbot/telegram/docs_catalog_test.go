package telegram_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

func TestSearch_blankQueryShowsHint(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Title: "Паспорт", Category: docsbot.CatPassport})

	b.ProcessUpdate(ctx, textUpdate("   "))

	require.True(t, has(sent.texts, "Напиши, что искать"), "sent %q", sent.texts)
	require.False(t, has(sent.texts, "Ничего не нашёл"))
}

// A search is recorded with whether it found anything, never with its text.
func TestSearch_recordsWhetherSomethingWasFound(t *testing.T) {
	tests := []struct {
		name   string
		query  string
		answer string
		empty  bool
	}{
		{"finds a saved document", "паспорт", "Нашёл", false},
		{"finds by the category label", "ID", "Нашёл", false},
		{"finds nothing and says how it searches", "диплом", "Ничего не нашёл по запросу «диплом»</b>\nИщу по названию и категории", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBot(t)
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			repo.Seed(docsbot.Document{
				UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindDocument,
				Category: docsbot.CatPassport, Title: "Паспорт РК", TgFileID: "f", TgFileUniqueID: "u",
			})
			update := &models.Update{Message: &models.Message{
				From: &models.User{ID: 100},
				Chat: models.Chat{ID: 100, Type: models.ChatTypePrivate},
				Text: tt.query,
			}}
			b.ProcessUpdate(ctx, update)

			require.True(t, has(sent.texts, tt.answer), "sent %q", sent.texts)
			empty := tt.empty
			require.Equal(t, []docsbot.Event{{
				User: docsbottest.TestUserID, Name: docsbot.EventSearch, Props: docsbot.EventProps{Empty: &empty},
			}}, repo.Events)
		})
	}
}

func TestSearch_eventFailureStillAnswers(t *testing.T) {
	b, sent, repo := newBot(t)
	repo.EventsErr = errors.New("db down")
	seedPassport(repo, "Паспорт РК", "u1")

	b.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), textUpdate("паспорт"))

	require.True(t, has(sent.texts, "Нашёл"), "sent %q", sent.texts)
	require.Empty(t, repo.Events)
}

func TestSearch_blankQueryIsNotRecorded(t *testing.T) {
	b, _, repo := newBot(t)

	b.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), textUpdate("   "))

	require.Empty(t, repo.Events)
}

func TestSearchBack_rerunsTheSearchOfItsMessage(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	repo.Seed(docsbot.Document{
		UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindDocument,
		Category: docsbot.CatPassport, Title: "Паспорт РК", TgFileID: "f", TgFileUniqueID: "u",
	})
	b.ProcessUpdate(ctx, textUpdate("паспорт"))

	for range 2 { // the query survives repeated «К списку»
		b.ProcessUpdate(ctx, dataCallbackMsg(sentMessageID, "d:sb"))
	}

	require.Len(t, sent.edits, 2)
	require.Equal(t, found(telegram.TextFoundTitle, 1, telegram.PluralDocumentOne), telegram.Glyphs(last(sent.edits)))
	require.Equal(t, []docsbot.EventName{docsbot.EventSearch}, repo.EventNames(), "redrawing the results is not a new search")
}

// found is the text of a search screen, with ordinary emoji.
func found(format string, args ...any) string { return "🔍 " + fmt.Sprintf(format, args...) }

// The results page through the remembered query: the buttons carry only the
// page, a stale page past the end shows the first one, and a card opened from
// a page returns to it.
func TestSearch_pages(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	var docs []docsbot.Document
	for i := range 25 {
		docs = append(docs, seedPassport(repo, fmt.Sprintf("Паспорт %d", i), fmt.Sprintf("u%d", i)))
	}
	b.ProcessUpdate(ctx, textUpdate("паспорт"))
	require.Equal(t, found(telegram.TextFoundMore, 10, 1, 10), telegram.Glyphs(last(sent.texts)))
	require.Contains(t, last(sent.markups), `"callback_data":"d:sb:2"`, "page 1 has a next page")
	require.NotContains(t, last(sent.markups), "паспорт", "the query is never in button data")

	steps := []struct {
		name      string
		press     func() string
		wantTitle string
		wantCards int
		wantIn    []string
		wantNot   []string
	}{
		{"next page", func() string { return "d:sb:2" }, found(telegram.TextFoundMore, 20, 11, 20), 10,
			[]string{`"d:sb:1"`, `"d:sb:3"`}, nil},
		{"the last page has the rest and no next", func() string { return "d:sb:3" },
			found(telegram.TextFoundRange, 25, telegram.PluralDocumentMany, 21, 25), 5,
			[]string{`"d:sb:2"`, `:s:3"`}, []string{`"d:sb:4"`}},
		{"a stale page past the end shows the first", func() string { return "d:sb:9" }, found(telegram.TextFoundMore, 10, 1, 10), 10,
			[]string{`"d:sb:2"`}, []string{`"d:sb:0"`}},
		{"back from a card opened on page 3 returns to it", func() string {
			b.ProcessUpdate(ctx, dataCallbackMsg(sentMessageID, "d:oc:"+string(docs[0].ID)+":s:3"))
			require.Contains(t, last(sent.editMarkups), `"d:sb:3"`, "the card's «К списку»")
			return "d:sb:3"
		}, found(telegram.TextFoundRange, 25, telegram.PluralDocumentMany, 21, 25), 5, []string{`"d:sb:2"`}, nil},
	}
	for _, step := range steps {
		b.ProcessUpdate(ctx, dataCallbackMsg(sentMessageID, step.press()))

		require.Equal(t, step.wantTitle, telegram.Glyphs(last(sent.edits)), step.name)
		markup := last(sent.editMarkups)
		require.Equal(t, step.wantCards, strings.Count(markup, `"d:oc:`), step.name)
		for _, s := range step.wantIn {
			require.Contains(t, markup, s, step.name)
		}
		for _, s := range step.wantNot {
			require.NotContains(t, markup, s, step.name)
		}
	}
}

// Losing the query, or a garbled button, leads to a screen that works.
func TestList_staleButtonsLandOnTheCatalog(t *testing.T) {
	for _, data := range []string{"d:sb", "d:sb:2", "d:sb:x", "d:lb", "d:lc", "d:lc:", "d:lc:nonsense:1"} {
		t.Run(data, func(t *testing.T) {
			b, sent, repo := newBot(t)
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			seedPassport(repo, "Паспорт", "u1")

			b.ProcessUpdate(ctx, dataCallback(data))

			require.Len(t, sent.edits, 1)
			require.Contains(t, sent.edits[0], fmt.Sprintf(telegram.TextCatalogTitle, 1))
			require.Equal(t, []string{"d:lc:" + string(docsbot.CatPassport) + ":1"}, buttonDatas(t, sent.editMarkups[0]))
			require.Empty(t, sent.texts)
		})
	}
}

// buttonDatas is the callback data of every button of a sent keyboard.
func buttonDatas(t *testing.T, markup string) []string {
	t.Helper()
	var kb models.InlineKeyboardMarkup
	require.NoError(t, json.Unmarshal([]byte(markup), &kb))
	var data []string
	for _, row := range kb.InlineKeyboard {
		for _, btn := range row {
			data = append(data, btn.CallbackData)
		}
	}
	return data
}

func TestList(t *testing.T) {
	doc := func(cat docsbot.Category) docsbot.Document { return docsbot.Document{Category: cat} }
	// The upload of what is not in the cloud is offered elsewhere.
	inTelegram := docsbot.Document{Category: docsbot.CatWork, BackupStatus: docsbot.BackupNone}
	tests := []struct {
		name string
		docs []docsbot.Document
		want string
		data []string // nil: no keyboard
	}{
		{name: "empty library", want: telegram.TextCatalogEmpty},
		{name: "saved documents", docs: []docsbot.Document{doc(docsbot.CatPassport), doc(docsbot.CatPassport), inTelegram},
			want: fmt.Sprintf(telegram.TextCatalogTitle, 3), data: []string{"d:lc:passport:1", "d:lc:work:1"}},
		{name: "only Inbox documents", docs: []docsbot.Document{doc(docsbot.CatInbox)},
			want: fmt.Sprintf(telegram.TextCatalogTitle, 1), data: []string{"d:lc:inbox:1"}},
		{name: "a retired category is counted once, in «Другое»", docs: []docsbot.Document{doc("contracts"), doc(docsbot.CatOther), doc(docsbot.CatInbox)},
			want: fmt.Sprintf(telegram.TextCatalogTitle, 3), data: []string{"d:lc:inbox:1", "d:lc:other:1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true, ExistsRes: true})
			for _, d := range tt.docs {
				d.UserID, d.Status = docsbottest.TestUserID, docsbot.StatusSaved
				repo.Seed(d)
			}

			b.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), commandUpdate("list"))

			require.Len(t, sent.texts, 1)
			require.Contains(t, sent.texts[0], tt.want)
			if tt.data == nil {
				require.Empty(t, sent.markups[0])
				return
			}
			require.Equal(t, tt.data, buttonDatas(t, sent.markups[0]))
		})
	}
}

func TestListCat(t *testing.T) {
	const total = 11 // one more than a page
	title := func(n int) string { return fmt.Sprintf(telegram.TextCategoryTitle, docsbot.CatPassport.Label(), n) }
	tests := []struct {
		name       string
		docs       int
		data       string
		press      func(*models.Update) *models.Update
		wantEdit   string // empty: nothing is edited
		wantCards  int
		wantMarkup []string
		noMarkup   []string
	}{
		{name: "first page links to the next", docs: total, data: "d:lc:passport:1",
			wantEdit: title(total), wantCards: 10, wantMarkup: []string{"d:lc:passport:2"}, noMarkup: []string{"d:lc:passport:0"}},
		{name: "last page links back", docs: total, data: "d:lc:passport:2",
			wantEdit: title(total), wantCards: 1, wantMarkup: []string{"d:lc:passport:1"}, noMarkup: []string{"d:lc:passport:3"}},
		{name: "page past the end shows the last page", docs: total, data: "d:lc:passport:99",
			wantEdit: title(total), wantCards: 1, wantMarkup: []string{"d:lc:passport:1"}},
		{name: "page below one shows the first page", docs: total, data: "d:lc:passport:-5",
			wantEdit: title(total), wantCards: 10, wantMarkup: []string{"d:lc:passport:2"}},
		{name: "unreadable page shows the first page", docs: total, data: "d:lc:passport:x",
			wantEdit: title(total), wantCards: 10, wantMarkup: []string{"d:lc:passport:2"}},
		{name: "missing page shows the first page", docs: total, data: "d:lc:passport",
			wantEdit: title(total), wantCards: 10, wantMarkup: []string{"d:lc:passport:2"}},
		{name: "category without documents", data: "d:lc:passport:1",
			wantEdit: fmt.Sprintf(telegram.TextCategoryEmpty, docsbot.CatPassport.Label()), wantMarkup: []string{"d:lb"}},
		{name: "exactly a page", docs: 10, data: "d:lc:passport:1",
			wantEdit: title(10), wantCards: 10, noMarkup: []string{"d:lc:passport:2"}},
		{name: "single document", docs: 1, data: "d:lc:passport:1",
			wantEdit: title(1), wantCards: 1, noMarkup: []string{"d:lc:passport:2"}},
		{name: "Inbox opens like a category", docs: total, data: "d:lc:inbox:1",
			wantEdit: fmt.Sprintf(telegram.TextCategoryEmpty, docsbot.CatInbox.Label()), wantMarkup: []string{"d:lb"}},
		{name: "message too old to edit", docs: 1, data: "d:lc:passport:1", press: inaccessible},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBot(t)
			for i := range tt.docs {
				seedPassport(repo, fmt.Sprintf("Паспорт %d", i), fmt.Sprintf("u%d", i))
			}
			update := dataCallback(tt.data)
			if tt.press != nil {
				update = tt.press(update)
			}

			b.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), update)

			if tt.wantEdit == "" {
				require.Empty(t, sent.edits)
				return
			}
			require.Len(t, sent.edits, 1)
			require.Contains(t, sent.edits[0], tt.wantEdit)
			require.Len(t, listed(sent.editMarkups[0]), tt.wantCards)
			for _, want := range tt.wantMarkup {
				require.Contains(t, sent.editMarkups[0], want)
			}
			for _, not := range tt.noMarkup {
				require.NotContains(t, sent.editMarkups[0], not)
			}
		})
	}
}

// The only document of a category moves away: its old page says so and leads on.
func TestListCat_lastDocumentMoved(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	doc := seedPassport(repo, "Полис", "u1")

	b.ProcessUpdate(ctx, dataCallback("d:oc:"+string(doc.ID)+":l:passport:1"))
	b.ProcessUpdate(ctx, dataCallback("d:sc:"+string(doc.ID)+":insurance"))
	require.Contains(t, last(sent.editMarkups), `"d:lc:passport:1"`, "«К списку»")
	b.ProcessUpdate(ctx, dataCallback("d:lc:passport:1"))

	require.Equal(t, "🪪 <b>Паспорт и ID</b>\nЗдесь нет документов.", telegram.Glyphs(last(sent.edits)))
	require.Equal(t, []string{"d:lb"}, buttonDatas(t, last(sent.editMarkups)))
}

// Every list is drawn the same with and without custom emoji: only the icons
// change, in the text and on the buttons.
func TestLists_ordinaryEmoji(t *testing.T) {
	expires := serviceToday().AddDate(1, 0, 0)
	tests := []struct {
		name   string
		update func() *models.Update
		text   string
		labels []string
	}{
		{"catalog", func() *models.Update { return dataCallback("d:lb") },
			"📁 <b>Мои документы · 2</b>\n🔍 Ищу по названию и категории. Напиши, например, «билет».",
			[]string{"📥 Входящие · 1", "Паспорт и ID · 1", "📅 Сроки · 1"}},
		{"category", func() *models.Update { return dataCallback("d:lc:passport:1") },
			"🪪 <b>Паспорт и ID · 1</b>\nСначала новые", []string{"⚠️ Паспорт", "К категориям"}},
		{"search", func() *models.Update { return dataCallbackMsg(sentMessageID, "d:sb:1") },
			"🔍 <b>Нашёл 2 документа</b>", []string{"⚠️ Паспорт", "Паспорт мамы", "К категориям"}},
		{"deadlines", func() *models.Update { return dataCallback("d:rmu") },
			"📅 <b>Ближайшие сроки</b>", []string{expires.Format("02.01.2006") + " · Паспорт мамы", "К категориям"}},
	}
	for _, tt := range tests {
		for _, custom := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, custom emoji %t", tt.name, custom), func(t *testing.T) {
				b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithCustomEmoji(custom))
				ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
				repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Category: docsbot.CatPassport,
					Title: "Паспорт", BackupStatus: docsbot.BackupFailed})
				doc := repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Category: docsbot.CatInbox, Title: "Паспорт мамы"})
				b.ProcessUpdate(ctx, dataCallback("d:rms:"+string(doc.ID)+":"+expires.Format("20060102")+":0"))
				b.ProcessUpdate(ctx, textUpdate("паспорт"))

				b.ProcessUpdate(ctx, tt.update())

				text, markup := last(sent.edits), last(sent.editMarkups)
				require.Equal(t, custom, strings.Contains(text, "<tg-emoji"))
				require.Equal(t, tt.text, telegram.Glyphs(text))
				require.Equal(t, tt.labels, telegram.Labels(t, markup))
				if !custom {
					require.NotContains(t, markup, "icon_custom_emoji_id")
				}
			})
		}
	}
}
