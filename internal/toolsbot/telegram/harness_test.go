package telegram_test

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"testing"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/toolsbot/telegram"
)

const (
	userTg  = int64(700100200300) // no timestamp or duration in a log contains it
	support = "support@most.example"
	token   = "123:abc"
)

// call is one request the bot made to Telegram.
type call struct{ method, chat, text string }

// api is the Bot API without a network, so a test may run it on a fake clock.
type api struct {
	mu     sync.Mutex // guards the fields: album answers come from timers
	calls  []call
	answer string // to sendMessage; "": ok
	down   bool   // no request gets through
}

func (a *api) Do(r *http.Request) (*http.Response, error) {
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	method := path.Base(r.URL.Path)
	a.calls = append(a.calls, call{method: method, chat: r.FormValue("chat_id"), text: r.FormValue("text")})
	if a.down { // as http.Client fails: the error carries the URL, token and all
		return nil, &url.Error{Op: "Post", URL: r.URL.String(), Err: errors.New("connection refused")}
	}
	body := `{"ok":true,"result":true}`
	if method == "sendMessage" {
		body = `{"ok":true,"result":{"message_id":1}}`
		if a.answer != "" {
			body = a.answer
		}
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

// all returns the calls so far.
func (a *api) all() []call {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]call(nil), a.calls...)
}

// env is the bot as cmd/toolsbot wires it, over the fake API.
type env struct {
	t    *testing.T
	api  *api
	logs *bytes.Buffer // everything logged, at Debug too
	bot  *tg.Bot
}

func newEnv(t *testing.T) *env {
	e := &env{t: t, api: &api{}, logs: &bytes.Buffer{}}
	e.restart()
	return e
}

// restart is the bot in a new process: its memory is gone.
func (e *env) restart() {
	e.t.Helper()
	log := slog.New(slog.NewJSONHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	b, err := tg.New(tg.Config{Token: token, GroupNotice: telegram.GroupNotice()}, nil, log, bot.WithHTTPClient(0, e.api))
	require.NoError(e.t, err)
	telegram.Register(b.Client(), telegram.Deps{Log: log, Support: support, AlbumTimer: b.AfterFunc})
	e.bot = b
}

// send handles u to the end; only an album is answered later, by a timer.
func (e *env) send(u *models.Update) { e.bot.Client().ProcessUpdate(e.t.Context(), u) }

// message is an update with a message of the user in the private chat, changed by
// fill.
func message(fill func(*models.Message)) *models.Update {
	m := &models.Message{ID: 1, From: &models.User{ID: userTg}, Chat: models.Chat{ID: userTg, Type: models.ChatTypePrivate}}
	fill(m)
	return &models.Update{ID: 1, Message: m}
}

// commandEntity is a message of s with a command entity of the given length at
// its start, whatever s is.
func commandEntity(s string, length int) *models.Update {
	return message(func(m *models.Message) {
		m.Text = s
		m.Entities = []models.MessageEntity{{Type: models.MessageEntityTypeBotCommand, Length: length}}
	})
}

// text is a message with s; the first word is a command if it starts with "/".
func text(s string) *models.Update {
	return message(func(m *models.Message) {
		m.Text = s
		if strings.HasPrefix(s, "/") {
			m.Entities = []models.MessageEntity{{Type: models.MessageEntityTypeBotCommand, Length: len(strings.Fields(s)[0])}}
		}
	})
}

func photo(m *models.Message) { m.Photo = []models.PhotoSize{{FileID: "photo-file-id"}} }

func document(m *models.Message) { m.Document = &models.Document{FileID: "document-file-id"} }

func video(m *models.Message) { m.Video = &models.Video{FileID: "video-file-id"} }

// part is a message of an album.
func part(group string, fill func(*models.Message)) *models.Update {
	return message(func(m *models.Message) {
		m.MediaGroupID = group
		fill(m)
	})
}

// pressed is a tap on a button of a message in a chat of typ.
func pressed(typ models.ChatType) *models.Update {
	return &models.Update{ID: 1, CallbackQuery: &models.CallbackQuery{
		ID: "cb", From: models.User{ID: userTg}, Data: "st:p:1",
		Message: models.MaybeInaccessibleMessage{Message: &models.Message{ID: 5, Chat: models.Chat{ID: userTg, Type: typ}}},
	}}
}
