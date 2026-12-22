package tg

import (
	"bufio"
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
	"testing/synctest"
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
	}, &fakeUsers{}, log, bot.WithServerURL(api.URL))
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
	queue := &testQueue{writes: writes, stopped: make(chan int, 1), done: make(chan struct{})}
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
	done    chan struct{}
}

func (q *testQueue) Start(context.Context) error { return nil }

func (q *testQueue) Stopped() <-chan struct{} { return q.done }

func (q *testQueue) Stop(context.Context) error {
	q.stopped <- len(q.writes)
	close(q.done)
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
	status, err := webhookStatus(t.Context(), addr, body)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status)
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

func (q *startupQueue) Stopped() <-chan struct{} { return nil }

func (q *startupQueue) Stop(ctx context.Context) error {
	q.stopped = true
	q.stopErr = ctx.Err()
	return q.stopErr
}

type testPinger func(context.Context) error

func (p testPinger) Ping(ctx context.Context) error { return p(ctx) }

func TestServerProbes(t *testing.T) {
	tests := []struct {
		name  string
		db    testPinger
		queue func() *testQueue
		drain bool
		want  int
	}{
		{name: "optional dependencies absent", want: http.StatusOK},
		{name: "healthy", db: func(context.Context) error { return nil },
			queue: func() *testQueue { return &testQueue{done: make(chan struct{})} }, want: http.StatusOK},
		{name: "database error", db: func(context.Context) error { return errors.New("database unavailable") }, want: http.StatusServiceUnavailable},
		{name: "database timeout", db: func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }, want: http.StatusServiceUnavailable},
		{name: "queue not started", queue: func() *testQueue { return &testQueue{} }, want: http.StatusServiceUnavailable},
		{name: "queue stopped", queue: func() *testQueue { done := make(chan struct{}); close(done); return &testQueue{done: done} }, want: http.StatusServiceUnavailable},
		{name: "draining", drain: true, want: http.StatusServiceUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				b := &Bot{log: discardLog()}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				var cfg ServerConfig
				if tt.queue != nil {
					cfg.Queue = tt.queue()
				}
				var pings int
				if tt.db != nil {
					cfg.DB = testPinger(func(ctx context.Context) error {
						pings++
						deadline, ok := ctx.Deadline()
						require.True(t, ok)
						require.LessOrEqual(t, time.Until(deadline), readinessTimeout)
						return tt.db(ctx)
					})
				}
				srv := b.server(ctx, cfg, newUpdateInbox(), nil)
				if tt.drain {
					cancel()
				}
				rec := httptest.NewRecorder()
				srv.Handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/healthz", nil))
				require.Equal(t, http.StatusOK, rec.Code)
				require.Zero(t, pings)
				rec = httptest.NewRecorder()
				srv.Handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/readyz", nil))
				require.Equal(t, tt.want, rec.Code)
			})
		})
	}
}

func TestReadinessDuringPing(t *testing.T) {
	for _, drain := range []bool{true, false} {
		t.Run(fmt.Sprintf("drain=%t", drain), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				b := &Bot{log: discardLog()}
				intake, cancel := context.WithCancel(t.Context())
				defer cancel()
				queue := &testQueue{done: make(chan struct{})}
				release := make(chan struct{})
				db := testPinger(func(ctx context.Context) error {
					select {
					case <-release:
						return nil
					case <-ctx.Done():
						return ctx.Err()
					}
				})
				srv := b.server(intake, ServerConfig{DB: db, Queue: queue}, newUpdateInbox(), nil)
				rec := httptest.NewRecorder()
				done := make(chan struct{})
				go func() {
					defer close(done)
					srv.Handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/readyz", nil))
				}()
				synctest.Wait()
				if drain {
					cancel()
				} else {
					close(queue.done)
					close(release)
				}
				<-done
				require.Equal(t, http.StatusServiceUnavailable, rec.Code)
			})
		})
	}
}

func TestServerBoundsBodyRead(t *testing.T) {
	b := &Bot{cfg: Config{Mode: ModeWebhook, WebhookSecret: testWebhookSecret}, log: discardLog()}
	inbox := newUpdateInbox()
	srv := b.server(t.Context(), ServerConfig{}, inbox, nil)
	require.Positive(t, srv.ReadHeaderTimeout)
	require.Positive(t, srv.ReadTimeout)
	require.Positive(t, srv.WriteTimeout)
	require.Positive(t, srv.IdleTimeout)

	// Shorten the production deadline while exercising the same net/http
	// body read and handler on a connection that never sends the entire body.
	srv.ReadTimeout = 100 * time.Millisecond
	server := httptest.NewUnstartedServer(srv.Handler)
	server.Config = srv
	server.Start()
	t.Cleanup(server.Close)

	dialer := net.Dialer{Timeout: time.Second}
	conn, err := dialer.DialContext(t.Context(), "tcp", server.Listener.Addr().String())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	require.NoError(t, conn.SetDeadline(time.Now().Add(3*time.Second)))
	_, err = fmt.Fprintf(conn, "POST %s HTTP/1.1\r\nHost: localhost\r\nX-Telegram-Bot-Api-Secret-Token: %s\r\nContent-Length: 100\r\n\r\n{", webhookPath, testWebhookSecret)
	require.NoError(t, err)
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusRequestTimeout, resp.StatusCode)
	require.NoError(t, resp.Body.Close())
	require.Empty(t, inbox.items)
}

func TestServeWorkerTakesNoTelegramIntake(t *testing.T) {
	for _, mode := range []Mode{ModeWebhook, ModePolling} {
		t.Run(string(mode), func(t *testing.T) {
			var mu sync.Mutex
			var calls []string
			b := runtimeBot(t, func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				calls = append(calls, r.URL.Path)
				mu.Unlock()
				if _, err := io.WriteString(w, `{"ok":true,"result":true}`); err != nil {
					t.Error(err)
				}
			}, discardLog())
			b.cfg.Mode = mode
			mux := http.NewServeMux()
			mux.HandleFunc("GET /privacy", func(http.ResponseWriter, *http.Request) {})
			lock := (&fakeCoordinator{}).newLock()
			queue := &testQueue{stopped: make(chan int, 1), done: make(chan struct{})}
			cfg := workerConfig(ServerConfig{DB: testPinger(func(context.Context) error { return nil }), Queue: queue, Mux: mux, Intake: lock})

			l := bindTestListener(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			finished := make(chan error, 1)
			go func() { finished <- b.serve(ctx, cfg, l) }()

			base := "http://" + l.Addr().String()
			require.Equal(t, http.StatusOK, probe(t, http.MethodGet, base+"/readyz"), "ready on database and queue alone")
			require.Equal(t, http.StatusNotFound, probe(t, http.MethodGet, base+"/privacy"), "no web pages")
			status, err := webhookStatus(t.Context(), l.Addr(), `{"update_id":1}`)
			require.NoError(t, err)
			require.NotEqual(t, http.StatusOK, status, "no webhook route")

			cancel()
			select {
			case err := <-finished:
				require.NoError(t, err)
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for shutdown")
			}
			require.Len(t, queue.stopped, 1, "the queue stops on shutdown")
			require.Zero(t, lock.tries, "the intake lock is never taken")
			mu.Lock()
			defer mu.Unlock()
			require.Empty(t, calls, "no setWebhook, getUpdates or any other Bot API call")
		})
	}
}

func probe(t *testing.T, method, url string) int {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, url, nil)
	require.NoError(t, err)
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	return resp.StatusCode
}
