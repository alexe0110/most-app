package telegram_test

import (
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/feedback"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// userMessage is a message of the user in their private chat; build adds what
// it carries.
func userMessage(id int, build func(*models.Message)) *models.Update {
	m := &models.Message{
		ID: id, Chat: private(), From: &models.User{ID: userTg, Username: "ivan_k", LanguageCode: "ru"},
	}
	build(m)
	return &models.Update{Message: m}
}

func withText(s string) func(*models.Message) { return func(m *models.Message) { m.Text = s } }

func withPhoto(group string) func(*models.Message) {
	return func(m *models.Message) {
		m.MediaGroupID = group
		m.Photo = []models.PhotoSize{{FileID: "ph-small"}, {FileID: "ph"}}
	}
}

func withDocument(m *models.Message) {
	m.Document = &models.Document{FileID: "doc", MimeType: "application/pdf"}
}

func withSticker(m *models.Message) { m.Sticker = &models.Sticker{FileID: "st", SetName: "x_by_bot"} }

// sentTo lists the texts Telegram took for chat, oldest first.
func (e *env) sentTo(chat int64) []string {
	var out []string
	for _, c := range e.api.all("sendMessage") {
		if !c.failed && c.form["chat_id"] == strconv.FormatInt(chat, 10) {
			out = append(out, c.form["text"])
		}
	}
	return out
}

// copies lists the copies Telegram took, as "to<-from:ids".
func (e *env) copies() []string {
	var out []string
	for _, method := range []string{"copyMessage", "copyMessages"} {
		for _, c := range e.api.all(method) {
			if !c.failed {
				out = append(out, c.form["chat_id"]+"<-"+c.form["from_chat_id"]+":"+c.form["message_id"]+c.form["message_ids"])
			}
		}
	}
	return out
}

// header is the request header the support chat got last.
func (e *env) header() string {
	sent := e.sentTo(supportChat)
	require.NotEmpty(e.t, sent, "no header in the support chat")
	return sent[len(sent)-1]
}

const thanks = "Спасибо, передал команде"

func TestFeedback_reachesSupportChat(t *testing.T) {
	tests := []struct {
		name      string
		messages  []*models.Update
		album     bool
		wantCopy  string
		wantLinks int // the header and the copies
	}{
		{name: "text", messages: []*models.Update{userMessage(55, withText("не работает"))}, wantCopy: "-1001<-100:55", wantLinks: 2},
		{name: "photo", messages: []*models.Update{userMessage(56, withPhoto(""))}, wantCopy: "-1001<-100:56", wantLinks: 2},
		{name: "document", messages: []*models.Update{userMessage(57, withDocument)}, wantCopy: "-1001<-100:57", wantLinks: 2},
		{
			name:     "album, as one request",
			messages: []*models.Update{userMessage(61, withPhoto("g1")), userMessage(62, withPhoto("g1"))},
			album:    true, wantCopy: "-1001<-100:[61,62]", wantLinks: 3,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)

			e.text("/feedback")
			prompt := e.api.last(t, "sendMessage")
			require.Contains(t, prompt.form["text"], "Напиши сообщение команде")
			require.Equal(t, []string{"st:fbx"}, prompt.data(t), "the prompt has a cancel")
			for _, m := range tt.messages {
				e.send(m)
			}
			if tt.album {
				e.timer.fire()
			}

			require.Equal(t, []string{tt.wantCopy}, e.copies())
			header := e.header()
			require.Contains(t, header, "Обращение в Most Stickers")
			require.Contains(t, header, "Telegram id: 100")
			require.Contains(t, header, "@ivan_k")
			require.Contains(t, header, "Источник: команда /feedback")
			require.Contains(t, e.api.lastText(t).form["text"], thanks)
			require.Len(t, e.repo.Feedbacks, 1)
			require.Equal(t, userID, e.repo.Feedbacks[0].Record.User)
			require.Equal(t, supportChat, e.repo.Feedbacks[0].Record.ChatID)
			require.Len(t, e.repo.Feedbacks[0].Record.MessageIDs, tt.wantLinks)
			require.Empty(t, e.repo.Live(userID), "a request is not a sticker")
			require.Empty(t, e.api.all("forwardMessage"))
		})
	}
}

// The support mode takes one message; a command or another button leaves it,
// and the next message is the bot's again.
func TestFeedback_modeEnds(t *testing.T) {
	tests := []struct {
		name  string
		leave func(e *env)
	}{
		{"after one request", func(e *env) { e.send(userMessage(55, withText("привет"))) }},
		{"on /packs", func(e *env) { e.text("/packs") }},
		{"on /newpack", func(e *env) { e.text("/newpack Коты") }},
		{"on an unknown command", func(e *env) { e.text("/what") }},
		{"on another button", func(e *env) { e.press("st:list") }},
		{"on cancel", func(e *env) { e.press("st:fbx") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			e.text("/feedback")
			tt.leave(e)
			copied := len(e.copies())

			e.photo("ph1", "😎")

			require.Len(t, e.copies(), copied, "the picture is not a request")
			require.Len(t, e.repo.Live(userID), 1, "it became a sticker")
		})
	}
}

func TestFeedback_cancel(t *testing.T) {
	e := defaultEnv(t)
	e.text("/feedback")

	e.press("st:fbx")

	require.Equal(t, "Хорошо, ничего не отправил.", e.api.last(t, "editMessageText").form["text"])
	require.Empty(t, e.copies())
	require.Empty(t, e.sentTo(supportChat))
}

func TestFeedback_unsupportedMediaKeepsTheMode(t *testing.T) {
	e := defaultEnv(t)
	e.text("/feedback")

	e.send(userMessage(70, withSticker))
	require.Contains(t, e.api.lastText(t).form["text"], "Принимаю текст, фото и файлы")
	require.Empty(t, e.copies())
	require.Empty(t, e.sets.Calls(), "the sticker is not offered for a pack")

	e.send(userMessage(71, withText("тогда словами")))
	require.Equal(t, []string{"-1001<-100:71"}, e.copies())
}

func TestFeedback_limit(t *testing.T) {
	tests := []struct {
		name       string
		recent     int
		wantPrompt bool
	}{
		{"the fifth request goes", feedback.MaxPerHour - 1, true},
		{"the sixth is refused at once", feedback.MaxPerHour, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			for range tt.recent {
				e.repo.SeedFeedback(userID, time.Now().Add(-time.Minute)) // the desk's hour is the wall clock's
			}

			e.text("/feedback")
			e.send(userMessage(55, withText("ещё")))

			sent := strings.Join(e.sentTo(userTg), "\n")
			require.Equal(t, tt.wantPrompt, strings.Contains(sent, "Напиши сообщение команде"))
			require.Equal(t, !tt.wantPrompt, strings.Contains(sent, "уже много обращений"))
			require.Equal(t, tt.wantPrompt, len(e.copies()) == 1, "refused at once: the message is the bot's again")
		})
	}
}

// A request that did not reach the team says so and gives the fallback
// contact; it never says it was sent. What reached the chat is still linked.
func TestFeedback_deliveryFails(t *testing.T) {
	tests := []struct {
		name      string
		fail      string // the method Telegram rejects
		wantLinks int
	}{
		{name: "the header", fail: "sendMessage"},
		{name: "the copy, after the header", fail: "copyMessage", wantLinks: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			e.text("/feedback")
			e.api.script(tt.fail, serverError())

			e.send(userMessage(55, withText("привет")))

			last := e.api.lastText(t).form["text"]
			require.Contains(t, last, "Не смог передать сообщение")
			require.Contains(t, last, fallback)
			require.NotContains(t, strings.Join(e.sentTo(userTg), "\n"), thanks)
			var links int
			if len(e.repo.Feedbacks) > 0 {
				links = len(e.repo.Feedbacks[0].Record.MessageIDs)
			}
			require.Equal(t, tt.wantLinks, links)
		})
	}
}

// Without a support chat both commands give the fallback contact and arm
// nothing.
func TestFeedback_notConfigured(t *testing.T) {
	for _, cmd := range []string{"/feedback", "/paysupport"} {
		t.Run(cmd, func(t *testing.T) {
			e := newEnvChat(t, fakeConverter(800, 600), 0)
			seedPaid(t, e, "ch1", e.now)

			e.text(cmd)
			e.send(userMessage(55, withText("привет")))

			sent := strings.Join(e.sentTo(userTg), "\n")
			require.Contains(t, sent, "Написать команде из бота сейчас нельзя")
			require.Contains(t, sent, fallback)
			require.NotContains(t, sent, thanks)
			require.Empty(t, e.copies())
			require.Empty(t, e.repo.Feedbacks)
		})
	}
}

// seedPaid records a Pro charge of the user at the given time.
func seedPaid(t *testing.T, e *env, charge string, at time.Time) {
	t.Helper()
	_, err := e.repo.AddPayment(t.Context(), stickerbot.Payment{
		User: userID, TgUserID: userTg, ChargeID: charge, Product: stickerbot.ProProduct, Amount: stickerbot.ProPrice,
	}, stickerbot.ProPeriod, at)
	require.NoError(t, err)
}

// albumTimer holds the flushes of support albums until the test fires them.
type albumTimer struct {
	mu  sync.Mutex
	fns []func()
}

func (a *albumTimer) after(_ time.Duration, f func()) func() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	i := len(a.fns)
	a.fns = append(a.fns, f)
	return func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		stopped := a.fns[i] != nil
		a.fns[i] = nil
		return stopped
	}
}

// fire runs the flushes still armed, once each.
func (a *albumTimer) fire() {
	a.mu.Lock()
	var due []func()
	for i, f := range a.fns {
		if f != nil {
			due = append(due, f)
			a.fns[i] = nil
		}
	}
	a.mu.Unlock()
	for _, f := range due {
		f()
	}
}
