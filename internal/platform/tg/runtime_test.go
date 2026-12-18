package tg

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"
)

const testWebhookSecret = "webhook-secret"

func runtimeBot(t *testing.T, apiHandler http.HandlerFunc, log *slog.Logger) *Bot {
	t.Helper()
	api := httptest.NewServer(apiHandler)
	t.Cleanup(api.Close)
	b, err := New(Config{
		Token: testToken, Mode: ModeWebhook, WebhookSecret: testWebhookSecret,
		PublicURL: "https://example.com",
	}, &fakeUsers{}, log, bot.WithServerURL(api.URL), bot.WithSkipGetMe())
	require.NoError(t, err)
	return b
}

func TestServeReturnsStartupFailure(t *testing.T) {
	tests := []struct {
		name, body, want string
		occupied         bool
	}{
		{"listener bind", "", "listen and serve", true},
		{"set webhook", "private-response-body", "set webhook", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			b := runtimeBot(t, func(w http.ResponseWriter, _ *http.Request) {
				_, err := io.WriteString(w, tt.body)
				if err != nil {
					t.Error(err)
				}
			}, slog.New(slog.NewJSONHandler(&logs, nil)))

			addr := "127.0.0.1:0"
			if tt.occupied {
				l := bindTestListener(t)
				addr = l.Addr().String()
			}
			err := b.Serve(t.Context(), ServerConfig{Addr: addr})
			require.ErrorContains(t, err, tt.want)
			require.NotContains(t, err.Error(), "private-response-body")
			require.NotContains(t, logs.String(), "private-response-body")
		})
	}
}

func TestSDKErrorHandlerOmitsUpdateBody(t *testing.T) {
	const body = `{"message":{"caption":"secret-caption","message_id":"bad-id"}}`
	var logs bytes.Buffer
	b := runtimeBot(t, nil, slog.New(slog.NewJSONHandler(&logs, nil)))
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, webhookPath, strings.NewReader(body))
	b.Client().WebhookHandler()(httptest.NewRecorder(), req)
	require.Contains(t, logs.String(), "telegram sdk error")
	require.Contains(t, logs.String(), "json.UnmarshalTypeError")
	require.NotContains(t, logs.String(), "secret-caption")
	require.NotContains(t, logs.String(), "bad-id")
}

func TestServeDrainsAcceptedPayments(t *testing.T) {
	b := runtimeBot(t, func(w http.ResponseWriter, _ *http.Request) {
		if _, err := io.WriteString(w, `{"ok":true,"result":true}`); err != nil {
			t.Error(err)
		}
	}, discardLog())
	started := make(chan struct{}, updateWorkers)
	checkout := make(chan struct{})
	b.Client().RegisterHandlerMatchFunc(func(u *models.Update) bool {
		return u.PreCheckoutQuery != nil
	}, func(context.Context, *bot.Bot, *models.Update) {
		close(checkout)
	})
	release := make(chan struct{})
	releaseWorkers := sync.OnceFunc(func() { close(release) })
	t.Cleanup(releaseWorkers)
	writes := make(chan string, updateWorkers+1)
	b.Client().RegisterHandlerMatchFunc(func(u *models.Update) bool {
		return u.Message != nil && u.Message.SuccessfulPayment != nil
	}, func(ctx context.Context, _ *bot.Bot, u *models.Update) {
		payment := u.Message.SuccessfulPayment.TelegramPaymentChargeID
		if payment != "queued-charge" {
			started <- struct{}{}
			<-release
		}
		if ctx.Err() == nil {
			writes <- payment
		}
	})

	l := bindTestListener(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	queue := &testQueue{writes: writes, stopped: make(chan int, 1)}
	finished := make(chan error, 1)
	go func() { finished <- b.serve(ctx, ServerConfig{Queue: queue}, l) }()
	for n := range updateWorkers {
		sendPayment(t, l.Addr(), n+1, fmt.Sprintf("charge-%d", n))
	}
	for range updateWorkers {
		waitSignal(t, started)
	}
	sendPayment(t, l.Addr(), updateWorkers+1, "queued-charge")
	sendRuntimeWebhook(t, l.Addr(), `{"update_id":1000,"pre_checkout_query":{"id":"query"}}`)
	waitSignal(t, checkout)

	cancel()
	waitSignal(t, l.closed)
	require.Empty(t, queue.stopped, "River must still be running while handlers can enqueue work")
	releaseWorkers()
	select {
	case err := <-finished:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for shutdown")
	}
	require.Len(t, queue.stopped, 1)
	require.Equal(t, updateWorkers+1, <-queue.stopped)
	require.Len(t, writes, updateWorkers+1)
}

type testQueue struct {
	writes  chan string
	stopped chan int
}

func (q *testQueue) Start(context.Context) error { return nil }

func (q *testQueue) Stop(context.Context) error {
	q.stopped <- len(q.writes)
	return nil
}

type testListener struct {
	net.Listener
	closed chan struct{}
	once   sync.Once
}

func (l *testListener) Close() error {
	err := l.Listener.Close()
	l.once.Do(func() { close(l.closed) })
	return err
}

func bindTestListener(t *testing.T) *testListener {
	t.Helper()
	var lc net.ListenConfig
	listener, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	l := &testListener{Listener: listener, closed: make(chan struct{})}
	t.Cleanup(func() {
		err := l.Close()
		if !errors.Is(err, net.ErrClosed) {
			require.NoError(t, err)
		}
	})
	return l
}

func sendPayment(t *testing.T, addr net.Addr, id int, charge string) {
	t.Helper()
	body := fmt.Sprintf(`{"update_id":%d,"message":{"chat":{"id":1,"type":"private"},"successful_payment":{"telegram_payment_charge_id":%q}}}`, id, charge)
	sendRuntimeWebhook(t, addr, body)
}

func sendRuntimeWebhook(t *testing.T, addr net.Addr, body string) {
	t.Helper()
	client := &http.Client{Timeout: 3 * time.Second}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+addr.String()+webhookPath, strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("X-Telegram-Bot-Api-Secret-Token", testWebhookSecret)
	resp, err := client.Do(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, http.StatusOK, resp.StatusCode)
}

func waitSignal(t *testing.T, ready <-chan struct{}) {
	t.Helper()
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for goroutine")
	}
}

func TestStartQueueCancelsStartup(t *testing.T) {
	for _, returnSuccess := range []bool{false, true} {
		t.Run(fmt.Sprintf("start succeeds during cancellation: %t", returnSuccess), func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			workCtx, cancelWork := context.WithCancel(context.WithoutCancel(ctx))
			defer cancelWork()
			queue := &startupQueue{starting: make(chan struct{}), returnSuccess: returnSuccess}
			finished := make(chan error, 1)
			go func() { finished <- startQueue(ctx, workCtx, queue, cancelWork) }()
			waitSignal(t, queue.starting)
			cancel()
			select {
			case err := <-finished:
				require.ErrorIs(t, err, context.Canceled)
			case <-time.After(time.Second):
				t.Fatal("startup cancellation did not reach River")
			}
			require.Equal(t, returnSuccess, queue.stopped)
			require.NoError(t, queue.stopErr)
		})
	}
}

type startupQueue struct {
	starting      chan struct{}
	returnSuccess bool
	stopped       bool
	stopErr       error
}

func (q *startupQueue) Start(ctx context.Context) error {
	close(q.starting)
	<-ctx.Done()
	if q.returnSuccess {
		return nil
	}
	return ctx.Err()
}

func (q *startupQueue) Stop(ctx context.Context) error {
	q.stopped = true
	q.stopErr = ctx.Err()
	return q.stopErr
}
