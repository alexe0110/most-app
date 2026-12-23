package telegram_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

// call is one request the bot made to the fake Bot API.
type call struct {
	method string
	msg    int               // the message sent or changed, 0 for other calls
	form   map[string]string // "text" of a photo is its caption
	photo  string            // the uploaded photo
	// failed means Telegram rejected the call: the user never saw it.
	failed bool
	// held means the call waits at a gate: Telegram has not acted on it yet.
	held bool
}

func (c call) markup(t *testing.T) models.InlineKeyboardMarkup {
	t.Helper()
	var kb models.InlineKeyboardMarkup
	if raw := c.form["reply_markup"]; raw != "" {
		require.NoError(t, json.Unmarshal([]byte(raw), &kb))
	}
	return kb
}

// data lists the callback data of the call's buttons, row by row.
func (c call) data(t *testing.T) []string {
	var out []string
	for _, row := range c.markup(t).InlineKeyboard {
		for _, b := range row {
			out = append(out, b.CallbackData+b.URL)
		}
	}
	return out
}

// button returns the data of the first button whose data starts with prefix.
func (c call) button(t *testing.T, prefix string) string {
	t.Helper()
	for _, d := range c.data(t) {
		if strings.HasPrefix(d, prefix) {
			return d
		}
	}
	require.Failf(t, "no button", "prefix %q in %v", prefix, c.data(t))
	return ""
}

// answer is a scripted Bot API answer to one call; the zero value is the
// normal "ok".
type answer struct {
	code       int    // error_code, also the HTTP status
	desc       string // description
	retryAfter int    // parameters.retry_after in seconds, sent only when > 0
	// applied means Telegram acted but the bot gets the error: a response lost
	// after success. The call counts as delivered.
	applied bool
	drop    bool // the connection breaks instead of an answer; code is not used
	plain   bool // Telegram takes the message and drops its entities; code is not used
}

// The answers below are shaped after the Bot API docs (Making requests and
// ResponseParameters, https://core.telegram.org/bots/api#making-requests),
// not captured from Telegram.

// tooManyRequests is flood control: the bot may retry after sec seconds.
func tooManyRequests(sec int) answer {
	return answer{
		code: http.StatusTooManyRequests, desc: fmt.Sprintf("Too Many Requests: retry after %d", sec), retryAfter: sec,
	}
}

// messageGone is the answer to editing a message that no longer exists.
func messageGone() answer {
	return answer{code: http.StatusBadRequest, desc: "Bad Request: message to edit not found"}
}

// serverError is Telegram failing before it acted.
func serverError() answer {
	return answer{code: http.StatusInternalServerError, desc: "Internal Server Error"}
}

// lostAnswer is a gateway error after Telegram already acted: the user sees
// the message, the bot never learns it was sent.
func lostAnswer() answer {
	return answer{code: http.StatusBadGateway, desc: "Bad Gateway", applied: true}
}

// write renders the error as the Bot API does: JSON with the HTTP status of
// its code.
func (ans answer) write(w http.ResponseWriter) {
	body := map[string]any{"ok": false, "error_code": ans.code, "description": ans.desc}
	if ans.retryAfter > 0 {
		body["parameters"] = map[string]int{"retry_after": ans.retryAfter}
	}
	w.WriteHeader(ans.code)
	// A failed write means the bot hung up; there is no one left to answer.
	_ = json.NewEncoder(w).Encode(body)
}

// api is the fake Bot API: it records calls and answers like Telegram, or as
// scripted. The zero value answers every call ok.
type api struct {
	mu      sync.Mutex // guards every field; the bot and the test use it at once
	calls   []call
	msgID   int
	answers map[string][]answer
	gates   map[string]*stickerbottest.Gate
}

// script queues one-shot answers for the next calls of method, in order; once
// they are used up the method answers ok again.
func (a *api) script(method string, answers ...answer) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.answers == nil {
		a.answers = map[string][]answer{}
	}
	a.answers[method] = append(a.answers[method], answers...)
}

// block holds later calls of method: each is recorded as held, waits at the
// gate until it is released or the bot gives up, then is answered. Blocking
// the method again releases its previous gate; newEnv releases every gate
// before the server closes.
//
// A call the bot gives up on is abandoned: marked failed without taking a
// scripted answer. The server learns of the bot's cancel asynchronously, so
// an abandoned call's state is final only once its handler returns: wait for
// settled before releasing the gate or reading the call.
func (a *api) block(method string) *stickerbottest.Gate {
	g := stickerbottest.NewGate()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.gates == nil {
		a.gates = map[string]*stickerbottest.Gate{}
	}
	if old := a.gates[method]; old != nil {
		old.Release()
	}
	a.gates[method] = g
	return g
}

// settled reports whether no call is held at a gate: each was answered or
// abandoned.
func (a *api) settled() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, c := range a.calls {
		if c.held {
			return false
		}
	}
	return true
}

// releaseAll lets every held call through, so the server can close.
func (a *api) releaseAll() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, g := range a.gates {
		g.Release()
	}
}

func (a *api) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	// Only a body that is not a form fails here; the call is still recorded,
	// with the fields it has.
	_ = r.ParseMultipartForm(1 << 20)
	form := map[string]string{}
	for k, v := range r.Form {
		form[k] = v[0]
	}
	if caption, ok := form["caption"]; ok {
		form["text"] = caption
	}
	file := "photo"
	if method == "editMessageMedia" {
		var media struct{ Media, Caption string }
		_ = json.Unmarshal([]byte(form["media"]), &media) // bad media is recorded as an empty photo
		form["text"], file = media.Caption, strings.TrimPrefix(media.Media, "attach://")
	}
	var photo []byte
	if f, _, err := r.FormFile(file); err == nil { // most calls upload none
		photo, _ = io.ReadAll(f) // an in-memory part always reads
	}
	var copied []int
	if method == "copyMessages" {
		_ = json.Unmarshal([]byte(form["message_ids"]), &copied) // a bad list copies nothing, as in Telegram
	}
	a.mu.Lock()
	i := len(a.calls)
	gate := a.gates[method]
	a.msgID++
	id := a.msgID
	msg, _ := strconv.Atoi(form["message_id"]) // none in a send, which makes a new one
	if strings.HasPrefix(method, "send") {
		msg = id
	}
	a.calls = append(a.calls, call{method: method, msg: msg, form: form, photo: string(photo), held: gate != nil})
	ids := make([]map[string]int, len(copied))
	for k := range copied {
		ids[k] = map[string]int{"message_id": a.msgID}
		a.msgID++
	}
	a.mu.Unlock()
	// Wait may report a release that came with the bot's cancel; a call the
	// bot gave up on never reaches Telegram either way.
	if gate != nil && (gate.Wait(r.Context()) != nil || r.Context().Err() != nil) {
		a.abandon(i)
		return
	}
	ans := a.answerTo(i, method)
	if ans.drop {
		panic(http.ErrAbortHandler) // how a handler closes the connection
	}
	w.Header().Set("Content-Type", "application/json")
	if ans.code != 0 {
		ans.write(w)
		return
	}
	body := `{"ok":true,"result":true}`
	switch method {
	case "sendMessage", "sendSticker", "sendPhoto", "sendInvoice":
		entities := form["entities"]
		if entities == "" || ans.plain {
			entities = "[]"
		}
		body = fmt.Sprintf(`{"ok":true,"result":{"message_id":%d,"chat":{"id":%d},"entities":%s}}`, id, userTg, entities)
	case "copyMessage":
		body = fmt.Sprintf(`{"ok":true,"result":{"message_id":%d}}`, id)
	case "copyMessages":
		result, _ := json.Marshal(ids) // a slice of maps always marshals
		body = fmt.Sprintf(`{"ok":true,"result":%s}`, result)
	}
	// A failed write means the bot hung up; there is no one left to answer.
	_, _ = io.WriteString(w, body)
}

// answerTo takes the next scripted answer of call i's method, the zero (ok)
// answer if there is none, and marks the call failed if Telegram rejects it.
func (a *api) answerTo(i int, method string) answer {
	a.mu.Lock()
	defer a.mu.Unlock()
	var ans answer
	if q := a.answers[method]; len(q) > 0 {
		ans, a.answers[method] = q[0], q[1:]
	}
	a.calls[i].failed = (ans.code != 0 || ans.drop) && !ans.applied
	a.calls[i].held = false
	return ans
}

// abandon marks call i failed: the bot gave up while it was held, before
// Telegram acted. It takes no scripted answer, so that goes to the next call.
func (a *api) abandon(i int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls[i].failed = true
	a.calls[i].held = false
}

// all returns the calls of a method, oldest first, every attempt included.
func (a *api) all(method string) []call {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []call
	for _, c := range a.calls {
		if c.method == method {
			out = append(out, c)
		}
	}
	return out
}

// index is the place of the first call that is wanted among all calls, -1 if
// there is none.
func (a *api) index(wanted func(call) bool) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.IndexFunc(a.calls, wanted)
}

// last returns the newest call of a method, failed or not.
func (a *api) last(t *testing.T, method string) call {
	t.Helper()
	cs := a.all(method)
	require.NotEmpty(t, cs, "no %s call", method)
	return cs[len(cs)-1]
}

// lastText is the newest text or caption the user sees: a sent or edited
// message that Telegram acted on and did not reject.
func (a *api) lastText(t *testing.T) call {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := len(a.calls) - 1; i >= 0; i-- {
		c := a.calls[i]
		switch c.method {
		case "sendMessage", "editMessageText", "sendPhoto", "editMessageCaption", "editMessageMedia":
			if !c.failed && !c.held {
				return c
			}
		}
	}
	require.Fail(t, "nothing shown")
	return call{}
}

func TestAPIScriptedAnswers(t *testing.T) {
	tests := []struct {
		name    string
		method  string
		ans     answer
		visible bool // Telegram acted despite the error
		check   func(*testing.T, error)
	}{
		{name: "429 on edit", method: "editMessageText", ans: tooManyRequests(3), check: func(t *testing.T, err error) {
			var rl *bot.TooManyRequestsError
			require.ErrorAs(t, err, &rl)
			require.Equal(t, 3, rl.RetryAfter)
		}},
		{name: "message gone on edit", method: "editMessageText", ans: messageGone(), check: func(t *testing.T, err error) {
			require.True(t, tg.IsMessageGone(err), err)
		}},
		{name: "5xx on edit", method: "editMessageText", ans: serverError()},
		{name: "5xx on send", method: "sendMessage", ans: serverError()},
		{name: "lost after send", method: "sendMessage", ans: lostAnswer(), visible: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			out := tg.NewSender(e.b, slog.New(slog.DiscardHandler))
			show := func(text string) error {
				if tt.method == "editMessageText" {
					return out.TryEdit(t.Context(), userTg, 50, text)
				}
				_, err := out.TrySend(t.Context(), userTg, text)
				return err
			}
			require.NoError(t, show("before"))
			e.api.script(tt.method, tt.ans)

			err := show("scripted")

			require.Error(t, err)
			if tt.check != nil {
				tt.check(t, err)
			}
			want := "before"
			if tt.visible {
				want = "scripted"
			}
			require.Equal(t, want, e.api.lastText(t).form["text"])
			require.Equal(t, !tt.visible, e.api.last(t, tt.method).failed)
			require.NoError(t, show("after"), "a scripted answer is used once")
			require.Equal(t, "after", e.api.lastText(t).form["text"])
			require.Len(t, e.api.all(tt.method), 3, "every attempt is a call")
		})
	}
}

func TestAPIBlockedCall(t *testing.T) {
	tests := []struct {
		name string
		// free ends the wait of the held call: the bot gives up on it, or the
		// test blocks the method again.
		free func(e *env, cancel context.CancelFunc)
		// answered means the held call took the scripted answer; an abandoned
		// call leaves it to the next one.
		answered bool
	}{
		{name: "cancel abandons it", free: func(_ *env, cancel context.CancelFunc) { cancel() }},
		{
			name: "a new block lets it through", answered: true,
			free: func(e *env, _ context.CancelFunc) { e.api.block("sendMessage").Release() },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			e.text("😎")
			shown := e.api.lastText(t).form["text"]
			gate := e.api.block("sendMessage")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			returned := make(chan error, 1)
			go func() {
				e.sendCtx(ctx, textUpdate(userTg, "/help"))
				returned <- nil // an update reports no error; only its return matters
			}()
			gate.RequireEntered(t)
			require.Equal(t, shown, e.api.lastText(t).form["text"], "a held call is not shown")
			e.api.script("sendMessage", serverError())

			tt.free(e, cancel)

			require.NoError(t, stickerbottest.RequireReturn(t, returned))
			require.Eventually(t, e.api.settled, stickerbottest.HangGuard, time.Millisecond, "the held call never ended")
			gate.Release()
			require.True(t, e.api.last(t, "sendMessage").failed, "the held call never reached the user")
			e.text("/help")
			require.Equal(t, !tt.answered, e.api.last(t, "sendMessage").failed, "the scripted answer is used once")
		})
	}
}

func TestAPIScriptIsolatedBetweenEnvs(t *testing.T) {
	scripted, plain := defaultEnv(t), defaultEnv(t)
	scripted.api.script("sendMessage", serverError())

	plain.text("/help")
	scripted.text("/help")

	require.False(t, plain.api.last(t, "sendMessage").failed)
	require.True(t, scripted.api.last(t, "sendMessage").failed)
}

// leakedVerb is a format verb Sprintf did not fill or was not asked to;
// looseUnit is a unit that may wrap to the next line without its number.
var (
	leakedVerb = regexp.MustCompile(`%[!sd]`)
	looseUnit  = regexp.MustCompile(`\d (МБ|⭐|%|мегапиксел|символ|секунд|минут|час|дн)`)
)

// requireTidyTexts checks what the user was shown in a test, whatever it is
// about: the rules of docs/texts.md and the limits of the Bot API.
func (a *api) requireTidyTexts(t *testing.T) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, c := range a.calls {
		for _, field := range []string{"text", "error_message", "title", "description", "prices"} {
			require.NotRegexp(t, leakedVerb, c.form[field], c.method)
			require.NotRegexp(t, looseUnit, c.form[field], c.method)
		}
		switch text := c.form["text"]; c.method {
		case "answerCallbackQuery":
			require.False(t, strings.HasSuffix(text, "."), "a toast has no full stop: %q", text)
			require.LessOrEqual(t, utf16Len(text), 200, text)
		case "sendPhoto", "editMessageCaption", "editMessageMedia":
			require.LessOrEqual(t, utf16Len(text), 1024, text)
		case "sendInvoice":
			require.LessOrEqual(t, utf16Len(c.form["title"]), 32, c.form["title"])
			require.LessOrEqual(t, utf16Len(c.form["description"]), 255, c.form["description"])
		}
	}
}

func utf16Len(s string) int { return len(utf16.Encode([]rune(s))) }
