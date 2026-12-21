package feedback

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/tg"
)

const (
	supportChat = int64(-1001)
	userChat    = int64(100) // the private chat of user 100 has their id
	testBotID   = int64(123) // from the test token
	headerID    = 777        // every sendMessage gets this id
	copyID      = 901        // the first copy gets this id
	testUser    = "u-1"      // the internal user id the middleware puts in ctx
)

var testTexts = Texts{
	Prompt: "prompt", Cancel: "cancel", Canceled: "canceled", Unavailable: "unavailable",
	Unsupported: "unsupported", Limit: "limit", Sent: "sent", Failed: "failed",
	Header: "header id=%d user=%s lang=%s from=%s at=%s", NoValue: "-", Answer: "answer",
	Delivered: "delivered", Blocked: "blocked", NotFound: "not found", NotDelivered: "not delivered",
}

// apiCall is one call that reached the fake Bot API.
type apiCall struct {
	method string
	chat   string // chat_id
	text   string // text of sendMessage and editMessageText
	from   string // from_chat_id of copyMessage(s)
	ids    string // message_id or message_ids of copyMessage(s)
	failed bool   // Telegram refused it
}

// fakeAPI is a Bot API stand-in: it records the calls and answers with fixed ids.
// Calls to a chat in blocked answer 403, to a chat in down 400; copyDown fails
// every copy. A refused call is recorded as failed.
type fakeAPI struct {
	mu       sync.Mutex
	calls    []apiCall
	blocked  map[string]bool
	down     map[string]bool
	copyDown bool
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseMultipartForm(1 << 20)
	c := apiCall{
		method: r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:], chat: r.FormValue("chat_id"),
		text: r.FormValue("text"), from: r.FormValue("from_chat_id"), ids: r.FormValue("message_id") + r.FormValue("message_ids"),
	}
	copying := c.method == "copyMessage" || c.method == "copyMessages"
	f.mu.Lock()
	blocked, down := f.blocked[c.chat], f.down[c.chat] || copying && f.copyDown
	c.failed = blocked || down
	f.calls = append(f.calls, c)
	f.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	switch {
	case blocked:
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`)
	case down:
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"ok":false,"error_code":400,"description":"Bad Request: message to copy not found"}`)
	case c.method == "copyMessages":
		var ids []int
		_ = json.Unmarshal([]byte(c.ids), &ids)
		result := make([]map[string]int, len(ids))
		for i := range ids {
			result[i] = map[string]int{"message_id": copyID + i}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	case c.method == "copyMessage":
		_, _ = fmt.Fprintf(w, `{"ok":true,"result":{"message_id":%d}}`, copyID)
	case c.method == "sendMessage":
		_, _ = fmt.Fprintf(w, `{"ok":true,"result":{"message_id":%d}}`, headerID)
	default:
		_, _ = io.WriteString(w, `{"ok":true,"result":true}`)
	}
}

// of returns the calls of one method, in order.
func (f *fakeAPI) of(method string) []apiCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []apiCall
	for _, c := range f.calls {
		if c.method == method {
			out = append(out, c)
		}
	}
	return out
}

// sent is the messages that went out, as "chat: text".
func (f *fakeAPI) sent() []string {
	var out []string
	for _, c := range f.of("sendMessage") {
		if !c.failed {
			out = append(out, c.chat+": "+c.text)
		}
	}
	return out
}

// copies is the copies that were made, as "to<-from:ids".
func (f *fakeAPI) copies() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.calls {
		if (c.method == "copyMessage" || c.method == "copyMessages") && !c.failed {
			out = append(out, c.chat+"<-"+c.from+":"+c.ids)
		}
	}
	return out
}

// fakeStore is Store in memory. tgUsers maps the internal ids to Telegram ids;
// a user missing from it is deleted, so their links are not found.
type fakeStore struct {
	mu        sync.Mutex
	records   []storedRequest
	tgUsers   map[string]int64
	err       error // every method fails with it
	recordErr error // Record fails with it
	authors   int   // Author calls
}

type storedRequest struct {
	user   string
	chatID int64
	ids    []int
	at     time.Time
}

func (s *fakeStore) CountSince(_ context.Context, user string, since time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return 0, s.err
	}
	n := 0
	for _, r := range s.records {
		if r.user == user && !r.at.Before(since) {
			n++
		}
	}
	return n, nil
}

func (s *fakeStore) Record(_ context.Context, user string, chatID int64, ids []int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	if s.recordErr != nil {
		return s.recordErr
	}
	s.records = append(s.records, storedRequest{user: user, chatID: chatID, ids: ids, at: time.Now()})
	return nil
}

func (s *fakeStore) Author(_ context.Context, chatID int64, msgID int) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.authors++
	if s.err != nil {
		return 0, s.err
	}
	for _, r := range s.records {
		for _, id := range r.ids {
			if r.chatID == chatID && id == msgID {
				if tgUser, ok := s.tgUsers[r.user]; ok {
					return tgUser, nil
				}
			}
		}
	}
	return 0, ErrNotFound
}

// seed stores a request of user made at the given time, for the limit.
func (s *fakeStore) seed(user string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records = append(s.records, storedRequest{user: user, at: at})
}

func (s *fakeStore) snapshot() []storedRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]storedRequest(nil), s.records...)
}

// fakeTracker records the sources of the requests that went through.
type fakeTracker struct {
	mu   sync.Mutex
	sent []string
}

func (t *fakeTracker) FeedbackSent(_ context.Context, user, source string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.sent = append(t.sent, user+":"+source)
}

func (t *fakeTracker) snapshot() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]string(nil), t.sent...)
}

// manualTimer fires nothing until the test calls fire.
type manualTimer struct {
	mu      sync.Mutex
	pending []*func()
}

func (m *manualTimer) after(_ time.Duration, f func()) func() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := &f
	m.pending = append(m.pending, p)
	return func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		was := *p != nil
		*p = nil
		return was
	}
}

// fire runs every timer that was not stopped, once.
func (m *manualTimer) fire() {
	m.mu.Lock()
	var run []func()
	for _, p := range m.pending {
		if *p != nil {
			run = append(run, *p)
			*p = nil
		}
	}
	m.pending = nil
	m.mu.Unlock()
	for _, f := range run {
		f()
	}
}

// lockedLog is a log sink safe for the album flush goroutines.
type lockedLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lockedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// env is a desk of a bot with the support chat set, used by user 100.
type env struct {
	desk    *Desk
	bot     *bot.Bot
	api     *fakeAPI
	store   *fakeStore
	tracker *fakeTracker
	timer   *manualTimer
	logs    *lockedLog
	ctx     context.Context
}

func newEnv(t *testing.T, chat int64) *env {
	t.Helper()
	api := &fakeAPI{blocked: map[string]bool{}, down: map[string]bool{}}
	ts := httptest.NewServer(api)
	t.Cleanup(ts.Close)
	b, err := bot.New("123:ABC", bot.WithServerURL(ts.URL), bot.WithSkipGetMe())
	require.NoError(t, err)
	e := &env{
		bot: b, api: api, store: &fakeStore{tgUsers: map[string]int64{testUser: userChat}},
		tracker: &fakeTracker{}, timer: &manualTimer{}, logs: &lockedLog{},
		ctx: tg.ContextWithUserID(t.Context(), testUser),
	}
	e.desk = e.newDesk(chat)
	return e
}

// newDesk is a desk over the env's API, store and timer: a second one stands
// for the process after a restart.
func (e *env) newDesk(chat int64) *Desk {
	return New(Config{
		Chat: chat, Store: e.store, Tracker: e.tracker, Texts: testTexts, CancelData: "x:cancel",
		After: e.timer.after, AlbumDebounce: time.Second,
		Log: slog.New(slog.NewJSONHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})
}

// start opens the mode of user 100 the way a bot's command does.
func (e *env) start() {
	e.desk.Start(e.ctx, e.bot, userChat, userChat, Entry{Source: "command", Context: "the command"})
}

// message routes an update the way a bot does: to the desk when it owns it.
// owned tells whether it did.
func (e *env) message(u *models.Update) (owned bool) {
	if !e.desk.Owns(u) {
		return false
	}
	e.desk.OnMessage(e.ctx, e.bot, u)
	return true
}

// userText is a text message of user 100 in their private chat.
func userText(id int, text string) *models.Update {
	return &models.Update{Message: &models.Message{
		ID: id, From: &models.User{ID: userChat, Username: "ivan_k", LanguageCode: "ru"},
		Chat: models.Chat{ID: userChat, Type: models.ChatTypePrivate}, Text: text,
	}}
}

// userPhoto is a photo of user 100, a part of album group when it is set.
func userPhoto(id int, group, caption string) *models.Update {
	return &models.Update{Message: &models.Message{
		ID: id, From: &models.User{ID: userChat}, Chat: models.Chat{ID: userChat, Type: models.ChatTypePrivate},
		MediaGroupID: group, Caption: caption, Photo: []models.PhotoSize{{FileID: "f"}},
	}}
}

// userVoice is a voice message of user 100, a part of album group when it is set.
func userVoice(id int, group string) *models.Update {
	return &models.Update{Message: &models.Message{
		ID: id, From: &models.User{ID: userChat}, Chat: models.Chat{ID: userChat, Type: models.ChatTypePrivate},
		MediaGroupID: group, Voice: &models.Voice{FileID: "v"},
	}}
}

// staffReply is a reply of staff member 555 in the support group to message replyTo.
func staffReply(replyTo int, text string) *models.Update {
	return &models.Update{Message: &models.Message{
		ID: 9, From: &models.User{ID: 555}, Chat: models.Chat{ID: supportChat, Type: models.ChatTypeSupergroup},
		Text: text, ReplyToMessage: &models.Message{ID: replyTo},
	}}
}
