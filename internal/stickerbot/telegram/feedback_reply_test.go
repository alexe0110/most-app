package telegram_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"
)

// Who replies in the support chat. The staff member's account must never
// reach the user.
const (
	botTg    = 123 // the test bot, by its token
	staffTg  = 555
	staffNik = "staff_ivan"
)

const (
	answerLead = "Ответ от команды Most:"
	delivered  = "Доставлено"
	notFound   = "Не доставлено: обращение не найдено"
)

// staffReply is a staff reply in the support group, message 9, to message
// replyTo written by replyFrom.
func staffReply(replyTo int, replyFrom int64, build func(*models.Message)) *models.Update {
	m := &models.Message{
		ID: 9, Chat: models.Chat{ID: supportChat, Type: models.ChatTypeSupergroup},
		From:           &models.User{ID: staffTg, Username: staffNik, FirstName: "Иван"},
		ReplyToMessage: &models.Message{ID: replyTo, From: &models.User{ID: replyFrom, IsBot: replyFrom == botTg}},
	}
	build(m)
	return &models.Update{Message: m}
}

// request makes the user send one request and returns the ids it left in the
// support chat: the header, then the copy.
func request(t *testing.T, e *env) (header, copied int) {
	t.Helper()
	e.text("/feedback")
	e.send(userMessage(55, withText("помогите")))
	require.Len(t, e.repo.Feedbacks, 1)
	ids := e.repo.Feedbacks[0].Record.MessageIDs
	require.Len(t, ids, 2)
	return ids[0], ids[1]
}

func TestFeedbackReply_deliveredByCopy(t *testing.T) {
	tests := []struct {
		name  string
		to    func(header, copied int) int
		build func(*models.Message)
	}{
		{"a text reply to the header", func(h, _ int) int { return h }, withText("Починили")},
		{"a text reply to the copy", func(_, c int) int { return c }, withText("Починили")},
		{"a photo reply", func(h, _ int) int { return h }, withPhoto("")},
		{"a document reply", func(h, _ int) int { return h }, withDocument},
		{"a sticker reply", func(h, _ int) int { return h }, withSticker},
		{"a voice reply", func(h, _ int) int { return h }, func(m *models.Message) { m.Voice = &models.Voice{FileID: "v"} }},
		{"a forwarded message as the reply: the copy carries no forward", func(h, _ int) int { return h }, func(m *models.Message) {
			m.Text = "переслано"
			m.ForwardOrigin = &models.MessageOrigin{Type: models.MessageOriginTypeUser}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			header, copied := request(t, e)
			before := len(e.copies())

			e.send(staffReply(tt.to(header, copied), botTg, tt.build))

			toUser := e.sentTo(userTg)
			require.Equal(t, answerLead, toUser[len(toUser)-1])
			require.Equal(t, []string{"100<--1001:9"}, e.copies()[before:], "the reply itself, copied by this bot")
			toStaff := e.sentTo(supportChat)
			require.Equal(t, delivered, toStaff[len(toStaff)-1])
			require.Empty(t, e.api.all("forwardMessage"), "never a forward: no staff account shows")
			require.NotContains(t, strings.Join(toUser, "\n"), staffNik)
		})
	}
}

// Only a reply in the support chat to a request of this bot is an answer.
func TestFeedbackReply_notAnAnswer(t *testing.T) {
	otherGroup := func(header, _ int) *models.Update {
		u := staffReply(header, botTg, withText("ответ"))
		u.Message.Chat = models.Chat{ID: -2002, Type: models.ChatTypeSupergroup}
		return u
	}
	byBot := func(header, _ int) *models.Update {
		u := staffReply(header, botTg, withText("ответ"))
		u.Message.From = &models.User{ID: 777, IsBot: true}
		return u
	}
	tests := []struct {
		name      string
		update    func(header, copied int) *models.Update
		wantStaff []string // what the support chat hears
	}{
		{name: "from another chat", update: otherGroup},
		{name: "written by a bot", update: byBot},
		{name: "to a staff member's message", update: func(int, int) *models.Update {
			return staffReply(12345, staffTg+1, withText("между собой"))
		}},
		{name: "to another bot's message", update: func(int, int) *models.Update {
			return staffReply(12345, 777, withText("ответ"))
		}},
		{name: "to this bot's message no request stands behind", wantStaff: []string{notFound}, update: func(int, int) *models.Update {
			return staffReply(12345, botTg, withText("ответ"))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			header, copied := request(t, e)
			toUser, toStaff, copies := len(e.sentTo(userTg)), len(e.sentTo(supportChat)), len(e.copies())

			e.send(tt.update(header, copied))

			require.Len(t, e.sentTo(userTg), toUser, "the user hears nothing")
			require.Len(t, e.copies(), copies)
			require.ElementsMatch(t, tt.wantStaff, e.sentTo(supportChat)[toStaff:])
		})
	}
}

// A user who deleted their data is not found: the reply is not delivered and
// nothing is written, so no profile comes back.
func TestFeedbackReply_deletedUser(t *testing.T) {
	e := defaultEnv(t)
	header, _ := request(t, e)
	e.press("st:wy")
	require.Empty(t, e.repo.Feedbacks, "the links went with the user")
	calls, copies := len(e.repo.Calls()), len(e.copies())

	e.send(staffReply(header, botTg, withText("ответ")))

	require.Equal(t, notFound, e.header())
	require.Len(t, e.copies(), copies)
	require.Equal(t, []string{"FeedbackAuthor"}, e.repo.Calls()[calls:], "it only reads")
}

func TestFeedbackReply_blockedUser(t *testing.T) {
	e := defaultEnv(t)
	header, _ := request(t, e)
	e.api.script("sendMessage", answer{code: http.StatusForbidden, desc: "Forbidden: bot was blocked by the user"})
	copies := len(e.copies())

	e.send(staffReply(header, botTg, withText("ответ")))

	require.Equal(t, "Не доставлено: пользователь заблокировал бота", e.header())
	require.Len(t, e.copies(), copies)
}

// When the support chat is the owner's private chat, a reply there that
// answers no request is an ordinary message of the bot.
func TestFeedbackReply_ordinaryInPrivateSupportChat(t *testing.T) {
	e := newEnvChat(t, fakeConverter(800, 600), userTg)
	u := userMessage(40, withPhoto(""))
	u.Message.ReplyToMessage = &models.Message{ID: 12345, From: &models.User{ID: botTg, IsBot: true}}

	e.send(u)

	require.Equal(t, "Какой эмодзи у стикера? Выбери или пришли свой.", e.api.lastText(t).form["text"])
	require.Empty(t, e.copies())
}
