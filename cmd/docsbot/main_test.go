package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-telegram/bot"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/config"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

func TestRun_dispatch(t *testing.T) {
	t.Setenv("BOT", "docsbot")
	t.Setenv("TELEGRAM_TOKEN", "")
	t.Setenv("FEEDBACK_CHAT_ID", "")
	t.Setenv("APP_ENV", "prod")
	t.Setenv("MEDIA_SLOTS", "invalid")
	t.Setenv("LOG_LEVEL", "invalid")
	tests := []struct {
		name      string
		args      []string
		wantError string
	}{
		{"runtime validates bot config", nil, "MEDIA_SLOTS"},
		{"migrate validates database config only", []string{"migrate"}, "LOG_LEVEL"},
		{"invalid command rejected before config", []string{"other"}, "usage:"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.ErrorContains(t, run(tt.args), tt.wantError)
		})
	}
}

func TestServe_roleDecidesTelegramCalls(t *testing.T) {
	tests := []struct {
		role      string
		wantCalls []string
	}{
		{config.RoleAll, []string{"setMyCommands", "setWebhook"}},
		{config.RoleWorker, nil},
	}
	for _, tt := range tests {
		t.Run(tt.role, func(t *testing.T) {
			var mu sync.Mutex
			var calls []string
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				calls = append(calls, r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:])
				mu.Unlock()
				_, err := io.WriteString(w, `{"ok":true,"result":true}`)
				if err != nil {
					t.Error(err)
				}
			}))
			t.Cleanup(api.Close)
			log := slog.New(slog.DiscardHandler)
			b, err := tg.New(tg.Config{Token: "123:abc", Mode: tg.ModeWebhook, PublicURL: "https://example.com", WebhookSecret: "s"},
				noUsers{}, log, bot.WithServerURL(api.URL))
			require.NoError(t, err)
			queue := &signalQueue{started: make(chan struct{}), done: make(chan struct{})}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			finished := make(chan error, 1)
			go func() {
				finished <- serve(ctx, tt.role, b, tg.ServerConfig{Addr: "127.0.0.1:0", Queue: queue}, log)
			}()
			select {
			case <-queue.started:
			case <-time.After(5 * time.Second):
				t.Fatal("queue did not start")
			}
			cancel()
			select {
			case err := <-finished:
				require.NoError(t, err)
			case <-time.After(5 * time.Second):
				t.Fatal("serve did not return")
			}
			mu.Lock()
			defer mu.Unlock()
			require.Equal(t, tt.wantCalls, calls)
		})
	}
}

type noUsers struct{}

func (noUsers) Ensure(context.Context, int64, string) (string, error) { return "", nil }

func (noUsers) Lookup(context.Context, int64) (string, bool, error) { return "", false, nil }

// signalQueue stands for River and stops at once. started closes when the
// server wires readiness to it, after the startup steps a role may skip.
type signalQueue struct {
	started, done chan struct{}
	once          sync.Once
}

func (q *signalQueue) Start(context.Context) error { return nil }

func (q *signalQueue) Stop(context.Context) error {
	close(q.done)
	return nil
}

func (q *signalQueue) Stopped() <-chan struct{} {
	q.once.Do(func() { close(q.started) })
	return q.done
}
