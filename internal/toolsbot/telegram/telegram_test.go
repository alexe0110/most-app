package telegram_test

import (
	"strconv"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/toolsbot/telegram"
)

// What each kind of message starts its answer with.
const (
	greeting   = "Привет! Я Most Tools."
	help       = "Фото и файлы я пока не обрабатываю"
	cancelled  = "Отменять нечего"
	contact    = "Есть вопрос, идея или что-то сломалось? Напиши в поддержку: " + support
	privacy    = "У меня нет ни базы данных, ни аккаунтов"
	noFiles    = "Обрабатывать фото и файлы я пока не умею"
	otherMedia = "Голосовые, видео, стикеры и похожие сообщения я не обрабатываю."
	unknown    = "Я понимаю только команды"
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
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			e.send(tt.update)
			require.Empty(t, e.api.all())
		})
	}
}

func TestGroup_noticeThenLeaves(t *testing.T) {
	e := newEnv(t)

	u := text("/start")
	u.Message.Chat = models.Chat{ID: -100, Type: models.ChatTypeGroup}
	e.send(u)

	require.Equal(t, []call{{"sendMessage", "-100", telegram.GroupNotice()}, {"leaveChat", "-100", ""}}, e.api.all())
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
// answer went through or Telegram refused it.
func TestLogsNameNobody(t *testing.T) {
	tests := []struct {
		name, answer string // of Telegram to a message
		wantLogged   string
	}{
		{"answered", "", "message from telegram"},
		{"refused", `{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`, "chat not found"},
		{"blocked", `{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`, "bot blocked by user"},
		{"Telegram is down", `{"ok":false,"error_code":502,"description":"Bad Gateway"}`, "send telegram message"},
		{"an answer cut short", `{"ok":true,"result":{"chat":{"id":700100200300,"username":"secret_name"},"text":"secret text"`, "send telegram message"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			e.api.answer = tt.answer
			who := func(m *models.Message) {
				m.From = &models.User{ID: userTg, FirstName: "secret first", Username: "secret_name"}
			}

			for _, u := range []*models.Update{
				message(func(m *models.Message) { who(m); m.Text = "secret text" }),
				message(func(m *models.Message) { who(m); photo(m); m.Caption = "secret caption" }),
				message(func(m *models.Message) {
					who(m)
					m.Document = &models.Document{FileID: "secret-id", FileName: "secret.pdf"}
				}),
				pressed(models.ChatTypePrivate),
			} {
				e.send(u)
			}

			require.Len(t, e.api.all(), 4)
			logs := e.logs.String()
			require.Contains(t, logs, tt.wantLogged)
			require.NotContains(t, logs, "secret")
			require.NotContains(t, logs, "file-id")
			require.NotContains(t, logs, strconv.FormatInt(userTg, 10), "no Telegram id either")
		})
	}
}
