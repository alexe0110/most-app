//go:build integration

package telegram_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/go-telegram/bot"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/db/dbtest"
	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/postgres"
	"github.com/alexe0110/most-app/internal/stickerbot/telegram"
)

func TestSuccessfulPaymentCommitsDuringShutdown(t *testing.T) {
	pool := dbtest.New(t)
	entered, release := make(chan struct{}), make(chan struct{})
	finishPayment := sync.OnceFunc(func() { close(release) })
	repo := &blockingPaymentRepo{Repo: postgres.NewRepo(pool), entered: entered, release: release}
	botAPI := httptest.NewServer(&api{})
	t.Cleanup(botAPI.Close)
	logs := &paymentRuntimeLog{Handler: slog.DiscardHandler, started: make(chan string, 1), stopping: make(chan struct{})}
	log := slog.New(logs)
	const secret = "test-webhook-secret"
	b, err := tg.New(tg.Config{Token: "123:ABC", Mode: tg.ModeWebhook, PublicURL: "https://example.com", WebhookSecret: secret},
		postgres.NewUsers(pool), log, bot.WithServerURL(botAPI.URL), bot.WithSkipGetMe())
	require.NoError(t, err)
	svc := stickerbot.NewService(stickerbot.Ports{Repo: repo}, botName, stickerbot.Titles{})
	telegram.Register(b.Client(), telegram.Deps{Log: log, Svc: svc})

	ctx, stop := context.WithCancel(t.Context())
	finished := make(chan struct{})
	var serveErr error
	go func() {
		defer close(finished)
		serveErr = b.Serve(ctx, tg.ServerConfig{Addr: "127.0.0.1:0"})
	}()
	t.Cleanup(func() {
		stop()
		finishPayment()
		awaitRuntimeEvent(t, finished)
	})

	const charge = "shutdown-payment"
	select {
	case addr := <-logs.started:
		postSuccessfulPayment(t, addr, secret, charge)
	case <-finished:
		t.Fatalf("bot exited before startup: %v", serveErr)
	case <-time.After(5 * time.Second):
		t.Fatal("bot did not start")
	}
	awaitRuntimeEvent(t, entered)
	stop()
	awaitRuntimeEvent(t, logs.stopping)
	finishPayment()
	awaitRuntimeEvent(t, finished)
	require.NoError(t, serveErr)

	paid, err := repo.Payment(t.Context(), charge)
	require.NoError(t, err)
	require.Equal(t, int64(userTg), paid.TgUserID)
	settings, err := repo.Settings(t.Context(), paid.User)
	require.NoError(t, err)
	require.WithinDuration(t, time.Now().Add(stickerbot.ProPeriod), settings.ProUntil, time.Minute)
}

type blockingPaymentRepo struct {
	*postgres.Repo
	entered chan<- struct{}
	release <-chan struct{}
}

func (r *blockingPaymentRepo) AddPayment(ctx context.Context, p stickerbot.Payment, period time.Duration, at time.Time) (stickerbot.Settlement, error) {
	close(r.entered)
	select {
	case <-r.release:
		return r.Repo.AddPayment(ctx, p, period, at)
	case <-ctx.Done():
		return stickerbot.Settlement{}, ctx.Err()
	}
}

type paymentRuntimeLog struct {
	slog.Handler
	started  chan string
	stopping chan struct{}
}

func (h *paymentRuntimeLog) Enabled(_ context.Context, level slog.Level) bool {
	return level == slog.LevelInfo
}

func (h *paymentRuntimeLog) Handle(_ context.Context, record slog.Record) error {
	switch record.Message {
	case "bot started":
		record.Attrs(func(attr slog.Attr) bool {
			if attr.Key != "addr" {
				return true
			}
			h.started <- attr.Value.String()
			return false
		})
	case "shutting down":
		close(h.stopping)
	}
	return nil
}

func postSuccessfulPayment(t *testing.T, addr, secret, charge string) {
	t.Helper()
	update := payment(charge)
	update.ID = 1
	body, err := json.Marshal(update)
	require.NoError(t, err)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+addr+"/tg/webhook", bytes.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("X-Telegram-Bot-Api-Secret-Token", secret)
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Do(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, http.StatusOK, resp.StatusCode)
}

func awaitRuntimeEvent(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for bot runtime")
	}
}
