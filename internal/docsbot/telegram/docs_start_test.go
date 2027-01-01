package telegram_test

import (
	"errors"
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

const greeting = "📁 <b>Most Files</b>\n" +
	"Сохраняй документы в Telegram и находи их по названию.\n\n" +
	"<blockquote>📎 <b>Пришли фото или файл</b>\n" +
	"Выбери категорию или сохрани во «Входящие» и разбери позже.</blockquote>\n\n" +
	"Облако для копий — /settings"

func startUpdate(payload string) *models.Update {
	u := textUpdate("/start " + payload)
	u.Message.Entities = []models.MessageEntity{{Type: models.MessageEntityTypeBotCommand, Offset: 0, Length: len("/start")}}
	return u
}

// What /start answers. A deep link goes before the choice between the greeting
// and the catalog.
func TestStart_answer(t *testing.T) {
	const catalog, inlineOff = "📁 <b>Мои документы · 1</b>", "📤 <b>Отправка в другие чаты выключена</b>"
	const fromTools = "📥 <b>Сохранить файл из Most Tools</b>\n\nСам я его не вижу"
	saved := func(repo *docsbottest.FakeRepo) { seedPassport(repo, "Паспорт", "u1") }
	pending := func(repo *docsbottest.FakeRepo) { seedPending(repo, 1) }
	named := []telegram.Option{telegram.WithBotUsername("most_files_bot")}
	tests := []struct {
		name    string
		payload string
		opts    []telegram.Option
		seed    func(*docsbottest.FakeRepo)
		want    string // how the only answer begins
	}{
		{name: "new user", want: greeting},
		{name: "a file without a category yet is not a document", seed: pending, want: greeting},
		{name: "returning user", seed: saved, want: catalog},
		{name: "spaces are no payload", payload: "  ", seed: saved, want: catalog},
		{name: "the catalog cannot be read", seed: func(repo *docsbottest.FakeRepo) { saved(repo); repo.Reminders.Err = errors.New("db down") }, want: greeting},
		{name: "campaign", payload: "ad_1", want: greeting},
		{name: "campaign, returning user", payload: "ad_1", seed: saved, want: greeting},
		{name: "from Most Tools", payload: "tools_save", want: fromTools},
		{name: "from Most Tools, returning user", payload: "tools_save", seed: saved, want: fromTools},
		{name: "nearly from Most Tools", payload: "tools_saved", seed: saved, want: greeting},
		{name: "inline is off: its switch", payload: "inline", opts: named, want: inlineOff},
		{name: "inline is off, returning user", payload: "inline", opts: named, seed: saved, want: inlineOff},
		{name: "inline is on: how to use it", payload: "inline", opts: named, seed: inlineOn, want: "Набери @most_files_bot и слово из названия"},
		{name: "inline is on, the bot does not know its name", payload: "inline", seed: inlineOn, want: greeting},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, tt.opts...)
			if tt.seed != nil {
				tt.seed(repo)
			}

			b.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), startUpdate(tt.payload))

			require.Len(t, sent.texts, 1)
			require.Empty(t, sent.edits)
			require.True(t, strings.HasPrefix(telegram.Glyphs(sent.texts[0]), tt.want), "sent %q", sent.texts)
			switch tt.want {
			case greeting:
				require.Equal(t, greeting, telegram.Glyphs(sent.texts[0]))
				require.Equal(t, []string{telegram.BtnHowItWorks}, telegram.Labels(t, sent.markups[0]))
				require.Equal(t, []string{"d:h"}, buttonDatas(t, sent.markups[0]))
			case inlineOff:
				require.Equal(t, []string{"d:inl:1", "d:st"}, buttonDatas(t, sent.markups[0]))
			}
		})
	}
}

func TestStart_recordsSource(t *testing.T) {
	yes := true
	tests := []struct {
		name    string
		payload string
		want    docsbot.EventProps
	}{
		{"campaign", "ad_1", docsbot.EventProps{Source: "ad_1", New: &yes}},
		{"from Most Tools", "tools_save", docsbot.EventProps{Source: "tools_save", New: &yes}},
		{"no payload", "", docsbot.EventProps{New: &yes}},
		{"malformed payload", "Ad-1", docsbot.EventProps{New: &yes}},
		{"inline button is navigation", "inline", docsbot.EventProps{New: &yes}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBot(t)

			b.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), startUpdate(tt.payload))

			require.Equal(t, []docsbot.Event{{User: docsbottest.TestUserID, Name: docsbot.EventStart, Props: tt.want}}, repo.Events)
			require.Len(t, sent.texts, 1)
		})
	}
}

func TestStart_eventFailureStillGreets(t *testing.T) {
	b, sent, repo := newBot(t)
	repo.EventsErr = errors.New("db down")

	b.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), startUpdate("ad_1"))

	require.Len(t, sent.texts, 1)
	require.Equal(t, greeting, telegram.Glyphs(sent.texts[0]))
}

// The link and the topic about other chats need what the deployment may not
// have; everything else is always there.
func TestHelp_root(t *testing.T) {
	const text = "❓ <b>Помощь</b>\n\n" +
		"🔍 <b>Найти документ</b>\nНапиши часть названия или категорию. Например, «полис» или «страховки».\nВсе документы — /list\n\n" +
		"📥 <b>Сохранить документ</b>\nПришли файл и выбери категорию."
	const link = "\n\n<a href=\"https://most.example/privacy\">Как я храню данные</a>"
	username, privacy := telegram.WithBotUsername("most_files_bot"), telegram.WithPrivacyURL("https://most.example/privacy")
	short := []string{"d:h:exp", "d:h:cloud", "d:h:pdf", "d:fb:h"}
	full := []string{"d:h:exp", "d:h:cloud", "d:h:pdf", "d:h:chats", "d:fb:h"}
	tests := []struct {
		name     string
		opts     []telegram.Option
		want     string
		wantData []string
	}{
		{"no options", nil, text, short},
		{"empty username and url", []telegram.Option{telegram.WithBotUsername(""), telegram.WithPrivacyURL("")}, text, short},
		{"username", []telegram.Option{username}, text, full},
		{"privacy url", []telegram.Option{privacy}, text + link, short},
		{"both", []telegram.Option{username, privacy}, text + link, full},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, _ := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, tt.opts...)
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

			b.ProcessUpdate(ctx, commandUpdate("help"))
			b.ProcessUpdate(ctx, dataCallback("d:h")) // «К справке» of a topic

			require.Len(t, sent.texts, 1)
			require.Len(t, sent.edits, 1)
			require.Equal(t, tt.want, telegram.Glyphs(sent.texts[0]))
			require.Equal(t, sent.texts, sent.edits, "the way back shows the same screen")
			require.Equal(t, sent.markups, sent.editMarkups)
			require.Equal(t, tt.wantData, buttonDatas(t, sent.markups[0]))
		})
	}
}

// A topic takes the place of the help, says only what the bot does, and leads back.
func TestHelp_topics(t *testing.T) {
	const pdf = `^📄 <b>Работа с PDF</b>\n\nПришли несколько новых фото альбомом.* до 10 страниц и до 20\x{a0}МБ фото\.\n\nГотовый PDF пришлю в чат.*\n\n`
	const root = `^❓ <b>Помощь</b>`
	all := []telegram.Option{telegram.WithBotUsername("most_files_bot"), telegram.WithYandex(yandexAuth{}, "Most Files")}
	tests := []struct {
		name     string
		data     string
		opts     []telegram.Option
		want     string // regexp
		wantData []string
	}{
		{"expiry", "d:h:exp", nil,
			`^📅 <b>Сроки и напоминания</b>\n\nОткрой документ и нажми «Ещё» → «Указать срок»\. Введи дату, например 31\.12\.\d{4}\.\n\n` +
				`Могу напомнить за 30\x{a0}дней, за неделю, за день или в день срока\.\n\n🔔 Время напоминания — 10:00 \([^)]+\)$`,
			[]string{"d:lb", "d:h"}},
		{"cloud", "d:h:cloud", nil, `подключи Google Диск: новые документы.*\n\n.*\n\nФайлы больше 20\x{a0}МБ в облако не загружаю\.$`, []string{"d:st:c", "d:h"}},
		{"cloud, a choice of two", "d:h:cloud", all, `^☁️ <b>Копии в облаке</b>\n\n.*подключи Google Диск или Яндекс Диск: `, []string{"d:st:c", "d:h"}},
		{"pdf", "d:h:pdf", nil, pdf + `Других действий с PDF здесь нет\.$`, []string{"d:h"}},
		{"pdf, with Most Tools", "d:h:pdf", []telegram.Option{telegram.WithToolsBot("most_tools_bot")},
			pdf + `Для остальной работы с PDF и фото есть отдельный бот — Most Tools\.$`, []string{"d:tl:help", "d:h"}},
		{"other chats", "d:h:chats", all, `^📤 <b>Отправка в другие чаты</b>\n\n.*<code>@most_files_bot полис</code>.*\n\nСписок документов видишь только ты\..*\n\n.*<code>@most_files_bot \+полис</code>.*Название тоже увидят все участники чата\.`, []string{"d:st:i", "d:h"}},
		{"other chats without the bot's name", "d:h:chats", nil, root, []string{"d:h:exp", "d:h:cloud", "d:h:pdf", "d:fb:h"}},
		{"a topic there is not", "d:h:zzz", nil, root, []string{"d:h:exp", "d:h:cloud", "d:h:pdf", "d:fb:h"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, _ := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, tt.opts...)
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

			b.ProcessUpdate(ctx, dataCallback(tt.data))

			require.Empty(t, sent.texts, "the message is edited in place")
			require.Equal(t, []int{7}, sent.editIDs)
			require.Regexp(t, tt.want, telegram.Glyphs(sent.edits[0]))
			require.NotContains(t, sent.edits[0], "%!", "no broken format verbs")
			require.Equal(t, tt.wantData, buttonDatas(t, sent.editMarkups[0]))

			b.ProcessUpdate(ctx, inaccessible(dataCallback(tt.data)))
			require.Len(t, sent.edits, 1, "nothing to edit any more")
			require.Empty(t, sent.texts)
		})
	}
}
