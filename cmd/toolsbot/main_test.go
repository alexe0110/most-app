package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-telegram/bot"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/config"
)

// The service and the arguments are checked before the config: each error is
// about what is wrong first.
func TestRun_dispatch(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		args    []string
		wantErr string
	}{
		{name: "service of another bot", env: map[string]string{"BOT": "stickerbot"}, wantErr: "BOT does not match toolsbot binary"},
		{name: "nothing to migrate", env: map[string]string{"BOT": "toolsbot"}, args: []string{"migrate"}, wantErr: "usage: toolsbot"},
		{name: "unknown command", args: []string{"other"}, wantErr: "usage: toolsbot"},
		{name: "no config", env: map[string]string{"BOT": "toolsbot"}, wantErr: "APP_ENV"},
		{name: "a part of the config", env: map[string]string{"APP_ENV": "dev", "TELEGRAM_TOKEN": "123:abc"}, wantErr: "TELEGRAM_BOT_USERNAME"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, k := range []string{"BOT", "APP_ENV", "LOG_LEVEL", "TELEGRAM_TOKEN", "TELEGRAM_MODE", "TELEGRAM_BOT_USERNAME", "TOOLS_SUPPORT"} {
				t.Setenv(k, tt.env[k])
			}
			require.ErrorContains(t, run(tt.args), tt.wantErr)
		})
	}
}

const (
	secret   = "webhook-secret"
	devBot   = `{"ok":true,"result":{"id":1,"is_bot":true,"username":"most_tools_dev_bot"}}`
	otherBot = `{"ok":true,"result":{"id":2,"is_bot":true,"username":"most_files_bot"}}`
)

func devConfig() config.Tools {
	return config.Tools{
		Env: "dev", HTTPAddr: "127.0.0.1:0", TelegramToken: "123:abc", TelegramMode: "webhook", TelegramWebhookSecret: secret,
		TelegramBotUsername: "Most_Tools_dev_bot", PublicURL: "https://tools.example", Support: "support@most.example",
	}
}

func TestServe_refusesToStart(t *testing.T) {
	tests := []struct {
		name, getMe string
		down        bool // the API does not answer at all
		busy        bool // another process listens on the port
		operations  string
		cancelAt    string // the method during which the process is told to stop
		wantErr     string
		wantCalls   []string
	}{
		{name: "the token of another bot", getMe: otherBot, wantErr: "the token belongs to @most_files_bot", wantCalls: []string{"getMe"}},
		{name: "an unknown operation", getMe: devBot, operations: "compress,rotate", wantErr: `TOOLS_OPERATIONS: unknown operation "rotate"`},
		{name: "a revoked token", getMe: `{"ok":false,"error_code":401,"description":"Unauthorized"}`, wantErr: "get me", wantCalls: []string{"getMe"}},
		{name: "Telegram is down", down: true, wantErr: "get me"},
		{name: "stopped while asking for the name", getMe: devBot, cancelAt: "getMe", wantErr: "get me", wantCalls: []string{"getMe"}},
		// The refused menu is not fatal by itself; the stop ends the start at the webhook.
		{name: "stopped while setting the menu", getMe: devBot, cancelAt: "setMyCommands", wantErr: "set webhook", wantCalls: []string{"getMe", "setMyCommands"}},
		{name: "stopped while setting the webhook", getMe: devBot, cancelAt: "setWebhook", wantErr: "set webhook", wantCalls: []string{"getMe", "setMyCommands", "setWebhook"}},
		{name: "the port is taken", getMe: devBot, busy: true, wantErr: "address already in use", wantCalls: []string{"getMe", "setMyCommands"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			api := newAPI(t, map[string]string{"getMe": tt.getMe})
			api.onCall = stopAt(t, tt.cancelAt, cancel)
			if tt.down {
				api.server.Close()
			}
			cfg := devConfig()
			cfg.Operations = tt.operations
			if tt.busy {
				cfg.HTTPAddr = takenAddr(t)
			}
			var logs bytes.Buffer
			log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

			err := serve(ctx, cfg, log, bot.WithServerURL(api.server.URL))

			require.ErrorContains(t, err, tt.wantErr)
			require.NotContains(t, err.Error(), cfg.TelegramToken)
			require.NotContains(t, logs.String(), cfg.TelegramToken)
			require.NotContains(t, logs.String(), "bot started")
			require.Equal(t, tt.cancelAt != "", errors.Is(err, context.Canceled), "the cause, under the private text")
			require.Equal(t, tt.wantCalls, api.methods(), "the start goes no further than the failure")
			require.Eventually(t, func() bool { return !botGoroutines() }, 5*time.Second, 10*time.Millisecond)
		})
	}
}

// stopAt stops the process while method is being answered: the answer never
// comes, so it cannot overtake the stop.
func stopAt(t *testing.T, method string, stop context.CancelFunc) func(*http.Request) bool {
	return func(r *http.Request) bool {
		if path.Base(r.URL.Path) != method {
			return true
		}
		// The server notices that the client gave up only after the body is read.
		_, err := io.Copy(io.Discard, r.Body)
		assert.NoError(t, err)
		stop()
		<-r.Context().Done()
		return false
	}
}

// takenAddr is an address that stays busy until the test ends.
func takenAddr(t *testing.T) string {
	t.Helper()
	var lc net.ListenConfig
	l, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, l.Close()) })
	return l.Addr().String()
}

// hungAPI accepts a request and never answers.
type hungAPI struct{}

func (hungAPI) Do(r *http.Request) (*http.Response, error) {
	<-r.Context().Done()
	return nil, r.Context().Err()
}

func TestServe_doesNotWaitForHungTelegram(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		err := serve(t.Context(), devConfig(), slog.New(slog.DiscardHandler), bot.WithHTTPClient(0, hungAPI{}))
		require.ErrorContains(t, err, "get me")
		require.LessOrEqual(t, time.Since(start), 30*time.Second)
	})
}

// The bot in webhook mode from start to stop, twice: nothing of the first process
// is needed by the second.
func TestServe_smoke(t *testing.T) {
	for _, tt := range []struct {
		name        string
		setCommands string
	}{
		{"first start", ""},
		{"second start, the menu is refused", `{"ok":false,"error_code":429,"description":"Too Many Requests"}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			api := newAPI(t, map[string]string{"getMe": devBot, "setMyCommands": tt.setCommands})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			started := addrHandler{Handler: slog.DiscardHandler, addr: make(chan string, 1)}
			finished := make(chan error, 1)
			go func() { finished <- serve(ctx, devConfig(), slog.New(started), bot.WithServerURL(api.server.URL)) }()
			base := "http://" + receive(t, started.addr)
			require.True(t, botGoroutines(), "the check sees a running bot")
			require.Equal(t, []string{"getMe", "setMyCommands", "setWebhook"}, api.methods())

			require.Equal(t, http.StatusOK, request(t, http.MethodGet, base+"/healthz", "", ""))
			require.Equal(t, http.StatusOK, request(t, http.MethodGet, base+"/readyz", "", ""))
			const update = `{"update_id":1,"message":{"message_id":1,"from":{"id":5},"chat":{"id":5,"type":"private"},"text":"/start","entities":[{"type":"bot_command","offset":0,"length":6}]}}`
			require.Equal(t, http.StatusUnauthorized, request(t, http.MethodPost, base+"/tg/webhook", "wrong", update))
			require.Equal(t, http.StatusOK, request(t, http.MethodPost, base+"/tg/webhook", secret, update))
			require.Contains(t, receive(t, api.sent), "Привет! Я Most Tools.")

			// An album accepted just before the stop is still answered.
			const part = `{"update_id":2,"message":{"message_id":2,"from":{"id":5},"chat":{"id":5,"type":"private"},"media_group_id":"alb","photo":[{"file_id":"f"}]}}`
			require.Equal(t, http.StatusOK, request(t, http.MethodPost, base+"/tg/webhook", secret, part))
			cancel()
			require.NoError(t, receive(t, finished))
			require.Len(t, api.sent, 1, "one answer, sent before the process ends")
			require.Contains(t, receive(t, api.sent), "Обрабатывать фото и файлы я пока не умею")
			require.Eventually(t, func() bool { return !botGoroutines() }, 5*time.Second, 10*time.Millisecond,
				"nothing of the bot outlives serve")
		})
	}
}

// An allowed operation from the photo to the file, through the bot's own download.
func TestServe_operation(t *testing.T) {
	var picture bytes.Buffer
	require.NoError(t, png.Encode(&picture, image.NewGray(image.Rect(0, 0, 20, 40))))
	api := newAPI(t, map[string]string{
		"getMe": devBot, "getFile": `{"ok":true,"result":{"file_id":"f","file_path":"photo.png"}}`, "photo.png": picture.String(),
	})
	requests := make(chan *http.Request, 10)
	api.onCall = func(r *http.Request) bool {
		if m := path.Base(r.URL.Path); m == "sendMessage" || m == "sendDocument" {
			assert.NoError(t, r.ParseMultipartForm(1<<20))
			requests <- r
		}
		return true
	}
	cfg := devConfig()
	cfg.Operations, cfg.MediaSlots, cfg.FilesBotUsername = "photo_pdf", 1, "most_files_dev_bot"
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := addrHandler{Handler: slog.DiscardHandler, addr: make(chan string, 1)}
	finished := make(chan error, 1)
	go func() { finished <- serve(ctx, cfg, slog.New(started), bot.WithServerURL(api.server.URL)) }()
	webhook := "http://" + receive(t, started.addr) + "/tg/webhook"

	const photo = `{"update_id":1,"message":{"message_id":1,"from":{"id":5},"chat":{"id":5,"type":"private"},"photo":[{"file_id":"f"}]}}`
	require.Equal(t, http.StatusOK, request(t, http.MethodPost, webhook, secret, photo))
	data := regexp.MustCompile(`t:pdf:\w+`).FindString(receive(t, requests).FormValue("reply_markup"))
	require.NotEmpty(t, data)
	tap := `{"update_id":2,"callback_query":{"id":"q","from":{"id":5},"data":"` + data + `","message":{"message_id":1,"date":1,"chat":{"id":5,"type":"private"}}}}`
	require.Equal(t, http.StatusOK, request(t, http.MethodPost, webhook, secret, tap))

	res := receive(t, requests)
	require.Equal(t, "sendDocument", path.Base(res.URL.Path))
	require.Contains(t, res.FormValue("caption"), "<b>Готово</b>\nPDF · 1\u00a0стр.")
	require.Contains(t, res.FormValue("reply_markup"), "Сохранить в Most Files")
	cancel()
	require.NoError(t, receive(t, finished))
}

// botGoroutines reports whether any goroutine runs code of the adapter or of the
// Telegram runtime.
func botGoroutines() bool {
	buf := make([]byte, 1<<20)
	stacks := string(buf[:runtime.Stack(buf, true)])
	return strings.Contains(stacks, "/internal/platform/tg.") || strings.Contains(stacks, "/internal/toolsbot/")
}

// api is a fake Bot API; answers are by method, "" is ok.
type api struct {
	server *httptest.Server
	sent   chan string              // the texts of the messages
	onCall func(*http.Request) bool // false: no answer
	mu     sync.Mutex               // guards calls
	calls  []string
}

func newAPI(t *testing.T, answers map[string]string) *api {
	t.Helper()
	a := &api{sent: make(chan string, 10)}
	a.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := path.Base(r.URL.Path)
		a.mu.Lock()
		a.calls = append(a.calls, method)
		a.mu.Unlock()
		if a.onCall != nil && !a.onCall(r) {
			return
		}
		body := answers[method]
		if body == "" {
			body = `{"ok":true,"result":true}`
		}
		if method == "sendMessage" {
			body = `{"ok":true,"result":{"message_id":1}}`
			a.sent <- r.FormValue("text")
		}
		if _, err := io.WriteString(w, body); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(a.server.Close)
	return a
}

func (a *api) methods() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.calls...)
}

// addrHandler reports the address of the "bot started" record, so a test knows
// the port and that the bot takes requests.
type addrHandler struct {
	slog.Handler
	addr chan string
}

func (addrHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h addrHandler) Handle(_ context.Context, r slog.Record) error {
	if r.Message == "bot started" {
		r.Attrs(func(a slog.Attr) bool {
			if a.Key == "addr" {
				h.addr <- a.Value.String()
			}
			return true
		})
	}
	return nil
}

func receive[T any](t *testing.T, from <-chan T) T {
	t.Helper()
	select {
	case v := <-from:
		return v
	case <-time.After(10 * time.Second):
		t.Fatal("timed out")
		panic("unreachable")
	}
}

// request returns the status of the bot's answer.
func request(t *testing.T, method, url, webhookSecret, body string) int {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, url, strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("X-Telegram-Bot-Api-Secret-Token", webhookSecret)
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	return resp.StatusCode
}
