package tg

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"
)

const testToken = "123:ABC"

// downloadBot is a Bot talking to a fake Bot API: getFile answers the metadata
// request and file serves the bytes.
func downloadBot(t *testing.T, getFile, file http.HandlerFunc) *Bot {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/file/") {
			file(w, r)
			return
		}
		getFile(w, r)
	}))
	t.Cleanup(ts.Close)

	api, err := bot.New(testToken, bot.WithServerURL(ts.URL), bot.WithSkipGetMe())
	require.NoError(t, err)
	return &Bot{
		api:  api,
		cfg:  Config{Token: testToken},
		http: &http.Client{Timeout: 5 * time.Second},
		log:  slog.New(slog.DiscardHandler),
	}
}

// fileInfo answers getFile with a file of the declared size.
func fileInfo(declared int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true,"result":{"file_id":"f","file_path":"secret-path.jpg","file_size":`+strconv.Itoa(declared)+`}}`)
	}
}

// fileBody serves n bytes of image/jpeg.
func fileBody(n int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(make([]byte, n))
	}
}

func TestBot_Download_sizeLimit(t *testing.T) {
	tests := []struct {
		name     string
		declared int // file_size reported by getFile
		served   int // bytes the file endpoint actually sends
		wantErr  error
	}{
		{"exactly the limit", MaxFileBytes, MaxFileBytes, nil},
		{"declared above the limit", MaxFileBytes + 1, MaxFileBytes + 1, ErrFileTooLarge},
		{"undeclared size above the limit", 0, MaxFileBytes + 1, ErrFileTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := downloadBot(t, fileInfo(tt.declared), fileBody(tt.served))

			data, mime, err := b.Download(t.Context(), "f")

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Len(t, data, tt.served)
			require.Equal(t, "image/jpeg", mime)
		})
	}
}

func TestBot_Download_getFileTooBig(t *testing.T) {
	getFile := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"ok":false,"error_code":400,"description":"Bad Request: file is too big"}`)
	}
	b := downloadBot(t, getFile, fileBody(1))

	_, _, err := b.Download(t.Context(), "f")

	require.ErrorIs(t, err, ErrFileTooLarge)
}

// A failed download must not carry the download link, which holds the bot token
// and the file path, nor what Telegram said about the file.
func TestBot_Download_errorsArePrivate(t *testing.T) {
	drop := func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}
	tests := []struct {
		name    string
		getFile http.HandlerFunc
		file    http.HandlerFunc
	}{
		{"getFile connection dropped", drop, fileBody(1)},
		{"getFile answer cut short", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `{"ok":true,"result":{"file_id":"secret-id","file_path":"secret-path.jpg"`)
		}, fileBody(1)},
		{"getFile bad status", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }, fileBody(1)},
		{"file path not fit for a link", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `{"ok":true,"result":{"file_id":"f","file_path":"secret%"}}`)
		}, fileBody(1)},
		{"file connection dropped", fileInfo(1), drop},
		{"file bad status", fileInfo(1), func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := downloadBot(t, tt.getFile, tt.file)

			_, _, err := b.Download(t.Context(), "f")

			require.Error(t, err)
			require.NotContains(t, err.Error(), testToken)
			require.NotContains(t, err.Error(), "secret")
		})
	}
}

func TestBot_DownloadLimited_remaining(t *testing.T) {
	for _, tc := range []struct {
		name             string
		declared, served int
		want             error
	}{
		{"exact", 0, 8, nil},
		{"unknown exceeds", 0, 9, ErrFileTooLarge},
		{"underreported", 1, 9, ErrFileTooLarge},
		{"metadata exceeds", 9, 1, ErrFileTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := downloadBot(t, fileInfo(tc.declared), fileBody(tc.served))
			data, _, err := b.DownloadLimited(t.Context(), "f", 8)
			require.ErrorIs(t, err, tc.want)
			if tc.want == nil {
				require.Len(t, data, 8)
			} else {
				require.Empty(t, data)
			}
		})
	}
}

// The whole chain New installs, for a bot with accounts and for one without:
// only the account differs.
func TestNew_middleware(t *testing.T) {
	type result struct {
		reached, hasDeadline bool
		userID               string // "": none in the context
		apiCalls             []string
	}
	private := chatMessage(models.ChatTypePrivate)
	inline := &models.Update{InlineQuery: &models.InlineQuery{From: &models.User{ID: 1}}}
	tests := []struct {
		name   string
		users  *fakeUsers // nil: no accounts
		update *models.Update
		want   result
	}{
		{"no accounts: a private message", nil, private, result{reached: true, hasDeadline: true}},
		{"no accounts: a private callback", nil, chatCallback(models.ChatTypePrivate), result{reached: true, hasDeadline: true}},
		{"no accounts: an inline query", nil, inline, result{reached: true, hasDeadline: true}},
		{"no accounts: a payment in a group", nil, paymentMessage(models.ChatTypeGroup, false), result{reached: true, hasDeadline: true}},
		{"no accounts: a group is left", nil, chatMessage(models.ChatTypeGroup), result{apiCalls: []string{"sendMessage", "leaveChat"}}},
		{"no accounts: a channel post is dropped", nil, chatMessage(models.ChatTypeChannel), result{}},
		{"accounts: a private message", &fakeUsers{id: "user-1"}, private, result{reached: true, hasDeadline: true, userID: "user-1"}},
		{"accounts: a known inline user", &fakeUsers{id: "user-1", found: true}, inline, result{reached: true, hasDeadline: true, userID: "user-1"}},
		{"accounts: a group is left", &fakeUsers{id: "user-1"}, chatMessage(models.ChatTypeGroup), result{apiCalls: []string{"sendMessage", "leaveChat"}}},
		{"accounts: a failing store drops the update", &fakeUsers{err: io.ErrUnexpectedEOF}, private, result{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got result
			var users Users // a nil *fakeUsers in it would not be nil
			if tt.users != nil {
				users = tt.users
			}
			b := newTestBot(t, users, discardLog(), &got.apiCalls)
			b.Client().RegisterHandlerMatchFunc(anyUpdate, func(ctx context.Context, _ *bot.Bot, _ *models.Update) {
				got.reached = true
				_, got.hasDeadline = ctx.Deadline()
				got.userID, _ = UserIDFromContext(ctx)
			})

			b.Client().ProcessUpdate(t.Context(), tt.update)

			require.Equal(t, tt.want, got)
		})
	}
}

func TestNew_recoversPanicWithoutAccounts(t *testing.T) {
	var logs bytes.Buffer
	b := newTestBot(t, nil, slog.New(slog.NewJSONHandler(&logs, nil)), new([]string))
	b.Client().RegisterHandlerMatchFunc(anyUpdate, func(context.Context, *bot.Bot, *models.Update) { panic("boom") })

	require.NotPanics(t, func() { b.Client().ProcessUpdate(t.Context(), chatMessage(models.ChatTypePrivate)) })

	require.Contains(t, logs.String(), "panic in telegram handler")
}

func anyUpdate(*models.Update) bool { return true }

// newTestBot is New over a fake Bot API that adds the methods called to calls.
// Updates are processed synchronously, and so are the calls.
func newTestBot(t *testing.T, users Users, log *slog.Logger, calls *[]string) *Bot {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*calls = append(*calls, r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:])
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true,"result":true}`)
	}))
	t.Cleanup(ts.Close)
	b, err := New(Config{Token: testToken, GroupNotice: "only private"}, users, log, bot.WithServerURL(ts.URL))
	require.NoError(t, err)
	return b
}
