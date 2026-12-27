package telegram_test

import (
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/toolsbot"
	"github.com/alexe0110/most-app/internal/toolsbot/telegram"
)

// What each kind of message starts its answer with.
const (
	greeting   = "Привет! Я Most Tools."
	help       = "Фото и файлы я пока не обрабатываю"
	cancelled  = "Отменять нечего"
	contact    = "Есть вопрос, идея или что-то сломалось? Напиши в поддержку: https://most.example/support?a=1&amp;b=2\n"
	privacy    = "У меня нет ни базы данных, ни аккаунтов"
	noFiles    = "Обрабатывать фото и файлы я пока не умею"
	otherMedia = "Голосовые, видео, стикеры и похожие сообщения я не обрабатываю."
	unknown    = "Я понимаю только команды"
	dropped    = "Отменил."
)

// How the answers begin when operations are allowed.
const (
	greetingOn   = "<b>Most Tools</b>\n\nПришли "
	helpOn       = "❓ <b>Как пользоваться</b>\nПришли "
	otherMediaOn = "Голосовые, видео, стикеры и похожие сообщения я не обрабатываю. Пришли"
	unknownOn    = "Текст я не разбираю"
)

func TestAnswers(t *testing.T) {
	tests := []struct {
		name   string
		update *models.Update
		want   string // how the only answer begins
	}{
		{"/start", text("/start"), greeting},
		{"/start with a deep link", text("/start promo_42"), greeting},
		{"/start with the bot's name", text("/start@most_tools_bot"), greeting},
		{"/start with both", text("/start@most_tools_bot promo_42"), greeting},
		{"/help", text("/help"), help},
		{"/cancel", text("/cancel"), cancelled},
		{"/support", text("/support"), contact},
		{"/privacy", text("/privacy@most_tools_bot"), privacy},
		{"a command of another bot", text("/convert"), unknown},
		{"a command that only begins like one", text("/starter"), unknown},
		{"a lone slash", text("/"), unknown},
		{"a command inside a text", message(func(m *models.Message) {
			m.Text = "see /start"
			m.Entities = []models.MessageEntity{{Type: models.MessageEntityTypeBotCommand, Offset: 4, Length: 6}}
		}), unknown},
		{"an entity longer than the text", message(func(m *models.Message) {
			m.Text = "/start"
			m.Entities = []models.MessageEntity{{Type: models.MessageEntityTypeBotCommand, Length: 99}}
		}), unknown},
		{"plain text", text("привет"), unknown},
		{"a photo", message(photo), noFiles},
		{"a photo with a command for a caption", message(func(m *models.Message) { photo(m); m.Caption = "/start" }), noFiles},
		{"a live photo", message(func(m *models.Message) { m.LivePhoto = &models.LivePhoto{} }), noFiles},
		{"a file", message(document), noFiles},
		{"a voice message", message(func(m *models.Message) { m.Voice = &models.Voice{} }), otherMedia},
		{"a video", message(video), otherMedia},
		{"a sticker", message(func(m *models.Message) { m.Sticker = &models.Sticker{} }), otherMedia},
		{"an animation, which also carries a file", message(func(m *models.Message) { document(m); m.Animation = &models.Animation{} }), otherMedia},
		{"a location", message(func(m *models.Message) { m.Location = &models.Location{} }), otherMedia},
		{"a file over 20 MB", message(func(m *models.Message) { m.Document = &models.Document{FileSize: 50 << 20} }), noFiles},
		{"a forwarded /start", message(func(m *models.Message) {
			*m = *text("/start").Message
			m.ForwardOrigin = &models.MessageOrigin{}
		}), greeting},
		{"a command followed by an emoji", text("/help 👋"), help},
		{"a command in capitals", text("/START"), unknown},
		{"a command after an emoji", message(func(m *models.Message) {
			m.Text = "👋 /start"
			m.Entities = []models.MessageEntity{{Type: models.MessageEntityTypeBotCommand, Offset: 3, Length: 6}} // in UTF-16
		}), unknown},
		{"a command entity of no length", commandEntity("/start", 0), unknown},
		{"a command entity of a negative length", commandEntity("/start", -1), unknown},
		// What a person can send or forward besides the above.
		{"a die", message(func(m *models.Message) { m.Dice = &models.Dice{Emoji: "🎲", Value: 3} }), otherMedia},
		{"a story", message(func(m *models.Message) { m.Story = &models.Story{} }), otherMedia},
		{"paid media", message(func(m *models.Message) { m.PaidMedia = &models.PaidMediaInfo{} }), otherMedia},
		{"a checklist", message(func(m *models.Message) { m.Checklist = &models.Checklist{} }), otherMedia},
		{"a game", message(func(m *models.Message) { m.Game = &models.Game{} }), otherMedia},
		{"a forwarded giveaway", message(func(m *models.Message) { m.Giveaway = &models.Giveaway{} }), otherMedia},
		{"forwarded giveaway winners", message(func(m *models.Message) { m.GiveawayWinners = &models.GiveawayWinners{} }), otherMedia},
		{"a forwarded invoice", message(func(m *models.Message) { m.Invoice = &models.Invoice{} }), otherMedia},
		{"a rich message", message(func(m *models.Message) { m.RichMessage = &models.RichMessage{} }), otherMedia},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)

			e.send(tt.update)

			calls := e.api.all()
			require.Len(t, calls, 1, "one answer and nothing else, no download above all")
			require.Equal(t, "sendMessage", calls[0].method)
			require.Equal(t, strconv.FormatInt(userTg, 10), calls[0].chat)
			require.True(t, len(calls[0].text) > len(tt.want) && calls[0].text[:len(tt.want)] == tt.want, calls[0].text)
			require.Empty(t, e.files.all())
		})
	}
}

// With operations allowed the commands describe them, and the rest that the bot
// does not take is answered as before.
func TestAnswers_operationsOn(t *testing.T) {
	const pdf, compress, jpg = "Собрать PDF", "Сжать фото до 1, 2 или 5\u00a0МБ или до своего размера", "Перевести WEBP в JPG"
	one := []toolsbot.Operation{toolsbot.OpCompress}
	tests := []struct {
		name    string
		ops     []toolsbot.Operation
		update  *models.Update
		want    string   // how the only answer begins
		with    []string // what it names
		without []string
	}{
		{name: "/start", ops: photosOn(), update: text("/start x"), want: greetingOn, with: []string{"Пришли фото или картинку файлом — помогу обработать.\n\n• Фото в PDF, сжатие и WEBP в JPG"},
			without: []string{"Страницы", "метаданных"}},
		{name: "/start with everything", ops: everythingOn(), update: text("/start"), want: greetingOn,
			with: []string{"Пришли фото или файл — помогу обработать.\n\n• Фото в PDF, сжатие и WEBP в JPG\n• Страницы и склейка PDF\n• Просмотр и очистка метаданных"}},
		{name: "/start with one operation", ops: one, update: text("/start"), want: greetingOn, with: []string{"• Сжатие фото"}, without: []string{"PDF", "WEBP"}},
		{name: "/start with merging and cleaning", ops: []toolsbot.Operation{toolsbot.OpPDFMerge, toolsbot.OpFileClean}, update: text("/start"), want: greetingOn,
			with: []string{"Пришли файл", "• Склейка PDF\n• Очистка метаданных"}, without: []string{"фото", "Страницы", "Просмотр"}},
		{name: "/help", ops: photosOn(), update: text("/help"), want: helpOn, with: []string{pdf, compress, jpg, "до 20\u00a0страниц", "до 20\u00a0МБ"}},
		{name: "/help with one operation", ops: one, update: text("/help"), want: helpOn, with: []string{compress}, without: []string{pdf, jpg, "Несколько"}},
		{name: "/start with PDFs only", ops: pdfsOn(), update: text("/start"), want: greetingOn, with: []string{"Пришли PDF — помогу", "• Страницы и склейка PDF"}, without: []string{"фото"}},
		{name: "/help with PDFs only", ops: pdfsOn(), update: text("/help"), want: helpOn,
			with: []string{"Пришли PDF — предложу", "Несколько PDF присылай альбомом", "Повернуть", "нужные страницы", "до 20\u00a0файлов, вместе до 20\u00a0МБ", "Беру PDF,"}, without: []string{pdf, "фото"}},
		{name: "/help with photos and PDFs", ops: slices.Concat(photosOn(), pdfsOn()), update: text("/help"), want: helpOn,
			with: []string{"Пришли фото, картинку файлом или PDF — предложу", "Несколько фото или PDF присылай", "Беру JPG, PNG, WEBP и PDF,"}, without: []string{"метаданные"}},
		{name: "/help with metadata only", ops: metadataOn(), update: text("/help"), want: helpOn,
			with: []string{"какие метаданные нашёл", "которые умею проверять", "HEIC, PDF, DOCX, XLSX и PPTX"}, without: []string{"Повернуть", "Склеить"}},
		{name: "/help with everything", ops: everythingOn(), update: text("/help"), want: helpOn, with: []string{pdf, jpg, "Склеить", "какие метаданные нашёл"}},
		{name: "plain text with PDFs only", ops: pdfsOn(), update: text("1-3"), want: unknownOn, with: []string{"пришли PDF."}},
		{name: "a voice message with PDFs only", ops: pdfsOn(), update: message(func(m *models.Message) { m.Voice = &models.Voice{} }), want: otherMediaOn, with: []string{"Пришли PDF."}},
		{name: "/cancel", ops: photosOn(), update: text("/cancel"), want: cancelled},
		{name: "/support", ops: photosOn(), update: text("/support"), want: contact},
		{name: "/privacy", ops: photosOn(), update: text("/privacy"), want: privacy, with: []string{"не дольше 15\u00a0минут"}},
		{name: "plain text", ops: photosOn(), update: text("привет"), want: unknownOn},
		{name: "a voice message", ops: photosOn(), update: message(func(m *models.Message) { m.Voice = &models.Voice{} }), want: otherMediaOn},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, tt.ops...)

			e.send(tt.update)

			require.Len(t, e.api.all(), 1)
			answer := e.last().text
			require.True(t, strings.HasPrefix(answer, tt.want), answer)
			for _, s := range tt.with {
				require.Contains(t, answer, s)
			}
			for _, s := range tt.without {
				require.NotContains(t, answer, s)
			}
		})
	}
}

func TestSilence(t *testing.T) {
	inGroup := func(u *models.Update) *models.Update {
		u.Message.Chat = models.Chat{ID: -100, Type: models.ChatTypeSupergroup}
		return u
	}
	tests := []struct {
		name   string
		update *models.Update
	}{
		{"an edited message", &models.Update{ID: 1, EditedMessage: text("/start").Message}},
		{"an edited photo", &models.Update{ID: 1, EditedMessage: message(photo).Message}},
		{"a pinned message", message(func(m *models.Message) {
			m.PinnedMessage = &models.MaybeInaccessibleMessage{Message: text("/start").Message}
		})},
		{"a payment", message(func(m *models.Message) { m.SuccessfulPayment = &models.SuccessfulPayment{} })},
		{"a payment in a group", inGroup(message(func(m *models.Message) { m.SuccessfulPayment = &models.SuccessfulPayment{} }))},
		{"a refund in a group", inGroup(message(func(m *models.Message) { m.RefundedPayment = &models.RefundedPayment{} }))},
		{"a payment that carries a text", message(func(m *models.Message) { m.Text = "/start"; m.SuccessfulPayment = &models.SuccessfulPayment{} })},
		{"a pre-checkout query", &models.Update{ID: 1, PreCheckoutQuery: &models.PreCheckoutQuery{ID: "q", From: &models.User{ID: userTg}}}},
		{"an inline query", &models.Update{ID: 1, InlineQuery: &models.InlineQuery{ID: "q", From: &models.User{ID: userTg}}}},
		{"no sender", message(func(m *models.Message) { m.From = nil; m.Text = "привет" })},
		{"no sender of an album", part("alb", func(m *models.Message) { m.From = nil; photo(m) })},
		{"a channel post", &models.Update{ID: 1, ChannelPost: &models.Message{Text: "/start", Chat: models.Chat{ID: -1, Type: models.ChatTypeChannel}}}},
		{"a button of a channel post", pressed(models.ChatTypeChannel)},
		{"the user blocked the bot", &models.Update{ID: 1, MyChatMember: &models.ChatMemberUpdated{Chat: models.Chat{ID: userTg, Type: models.ChatTypePrivate}}}},
		{"an empty message", message(func(*models.Message) {})},
		{"a command entity without a text", commandEntity("", 1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			e.send(tt.update)
			require.Empty(t, e.api.all())
		})
	}
}

// Every kind of update the SDK knows, empty: nobody to answer, and nothing
// panics, in the match functions above all, which run outside the recover
// middleware.
func TestEmptyUpdates(t *testing.T) {
	kinds := reflect.TypeFor[models.Update]()
	for i := range kinds.NumField() {
		field := kinds.Field(i)
		if field.Type.Kind() != reflect.Pointer {
			continue // the id
		}
		t.Run(field.Name, func(t *testing.T) {
			e := newEnv(t)
			u := &models.Update{ID: 1}
			reflect.ValueOf(u).Elem().Field(i).Set(reflect.New(field.Type.Elem()))

			e.send(u)

			require.Empty(t, e.api.all())
		})
	}
}

func TestGroup_noticeThenLeaves(t *testing.T) {
	command := text("/start")
	command.Message.Chat = models.Chat{ID: -100, Type: models.ChatTypeGroup}
	button := pressed(models.ChatTypeGroup)
	button.CallbackQuery.Message.Message.Chat.ID = -100
	tests := []struct {
		name   string
		update *models.Update
		down   bool // the network is down: both calls fail and are logged
	}{
		{name: "a command", update: command},
		{name: "a button", update: button},
		{name: "no network", update: command, down: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			e.api.down = tt.down

			e.send(tt.update)

			require.Equal(t, []call{{"sendMessage", "-100", telegram.GroupNotice()}, {"leaveChat", "-100", ""}}, e.api.all())
			require.NotContains(t, e.logs.String(), token)
		})
	}
}

func TestDeadButton(t *testing.T) {
	inaccessible := pressed(models.ChatTypePrivate)
	inaccessible.CallbackQuery.Message = models.MaybeInaccessibleMessage{
		Type:                models.MaybeInaccessibleMessageTypeInaccessibleMessage,
		InaccessibleMessage: &models.InaccessibleMessage{Chat: models.Chat{ID: userTg, Type: models.ChatTypePrivate}},
	}
	for name, u := range map[string]*models.Update{"a foreign button": pressed(models.ChatTypePrivate), "of a message too old": inaccessible} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.send(u)
			require.Equal(t, []call{{"answerCallbackQuery", "", "Эта кнопка не работает. Список команд — в /help"}}, e.api.all())
		})
	}
}

// What /privacy says about the log: it holds nothing of the user, whether the
// answer went through or not. Nor does it hold the token.
func TestLogsNameNobody(t *testing.T) {
	for name, ops := range map[string][]toolsbot.Operation{"off": nil, "on": photosOn()} {
		t.Run(name, func(t *testing.T) { testLogsNameNobody(t, ops) })
	}
}

func testLogsNameNobody(t *testing.T, ops []toolsbot.Operation) {
	tests := []struct {
		name, answer string // of Telegram to a message
		down         bool   // the network is down
		wantLogged   string
	}{
		{name: "answered", wantLogged: "message from telegram"},
		{name: "refused", answer: `{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`, wantLogged: "chat not found"},
		{name: "blocked", answer: `{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`, wantLogged: "bot blocked by user"},
		{name: "flood limit", answer: `{"ok":false,"error_code":429,"description":"Too Many Requests: retry after 5","parameters":{"retry_after":5}}`, wantLogged: "retry after 5"},
		{name: "Telegram is down", answer: `{"ok":false,"error_code":502,"description":"Bad Gateway"}`, wantLogged: "send telegram message"},
		{name: "an answer cut short", answer: `{"ok":true,"result":{"chat":{"id":700100200300,"username":"secret_name"},"text":"secret text"`, wantLogged: "send telegram message"},
		{name: "no network", down: true, wantLogged: "send telegram message"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newEnv(t, ops...)
				e.api.answers["sendMessage"], e.api.down = tt.answer, tt.down
				who := func(m *models.Message) {
					m.From = &models.User{ID: userTg, FirstName: "secret first", Username: "secret_name"}
				}

				for _, u := range []*models.Update{
					message(func(m *models.Message) { who(m); m.Text = "secret text" }),
					message(func(m *models.Message) { who(m); photo(m); m.Caption = "secret caption" }),
					message(func(m *models.Message) {
						who(m)
						m.ID = 2
						m.Document = &models.Document{FileID: "secret-id", FileName: "secret.png", MimeType: "image/png"}
					}),
					part("secret-album", func(m *models.Message) { who(m); photo(m); m.ID, m.Caption = 3, "secret caption" }),
					pressed(models.ChatTypePrivate),
				} {
					e.send(u)
				}
				wait(longerThanAnAlbum) // the album is answered by a timer

				answered := slices.DeleteFunc(e.api.all(), func(c call) bool { return c.method == "editMessageReplyMarkup" })
				require.Len(t, answered, 5)
				logs := e.logs.String()
				require.Contains(t, logs, tt.wantLogged)
				require.NotContains(t, logs, "secret")
				require.NotContains(t, logs, "file-id")
				require.NotContains(t, logs, strconv.FormatInt(userTg, 10), "no Telegram id either")
				require.NotContains(t, logs, token)
			})
		})
	}
}

// Icons are custom emoji unless they are off or Telegram refuses them; then the message
// goes once more with ordinary ones, and nothing else is repeated.
func TestIcons(t *testing.T) {
	const (
		refused  = `{"ok":false,"error_code":400,"description":"Bad Request: invalid custom emoji identifier specified"}`
		noAnswer = `{"ok":false,"error_code":502,"description":"Bad Gateway: invalid custom emoji identifier"}`
		plain    = "🖼️ <b>Что сделать с фото?</b>"
	)
	tests := []struct {
		name   string
		off    bool   // CUSTOM_EMOJI
		answer string // of Telegram to the first call
		calls  int
		shown  string // how the message begins, "" when there is none
	}{
		{name: "on", calls: 1, shown: `<tg-emoji emoji-id="`},
		{name: "off", off: true, calls: 1, shown: plain},
		{name: "refused", answer: refused, calls: 2, shown: plain},
		{name: "no answer: it may have arrived", answer: noAnswer, calls: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, photosOn()...)
			e.custom = !tt.off
			e.restart()
			calls := 0
			e.api.on["sendMessage"] = func(*http.Request) {
				if calls++; calls == 1 {
					e.api.answers["sendMessage"] = tt.answer
				} else {
					delete(e.api.answers, "sendMessage")
				}
			}

			e.send(e.picture(1, 20, 40))

			require.Equal(t, tt.calls, calls)
			if tt.shown == "" {
				require.Empty(t, e.messages())
				return
			}
			require.True(t, strings.HasPrefix(e.last().text, tt.shown), e.last().text)
			e.tap(toPDF)
			require.Equal(t, []string{"done"}, e.outcomes())
			require.Len(t, e.files.all(), 1)
		})
	}
}
