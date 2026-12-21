package tg

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/go-telegram/bot"
)

const (
	shutdownTimeout   = 10 * time.Second
	readHeaderTimeout = 2 * time.Second
	readTimeout       = 5 * time.Second
	// OAuth callbacks can spend 30 seconds on the exchange and notification
	// and another 10 seconds on claim cleanup before redirecting.
	writeTimeout     = 45 * time.Second
	idleTimeout      = 30 * time.Second
	readinessTimeout = time.Second
)

type workQueue interface {
	Start(context.Context) error
	Stop(context.Context) error
	Stopped() <-chan struct{}
}

type databasePinger interface {
	Ping(context.Context) error
}

// ServerConfig wires a bot's HTTP routes and optional background queue.
type ServerConfig struct {
	Addr, Env string
	Mux       *http.ServeMux
	Queue     workQueue
	DB        databasePinger
	// Intake, when set, lets the process take updates only while it holds the
	// lock; nil takes them unconditionally.
	Intake IntakeLock
}

// Serve runs HTTP and Telegram intake, then drains accepted updates before
// stopping the optional background queue. It must only be called once.
func (b *Bot) Serve(ctx context.Context, cfg ServerConfig) error {
	var lc net.ListenConfig
	listener, err := lc.Listen(ctx, "tcp", cfg.Addr)
	if err != nil {
		return fmt.Errorf("listen and serve: %w", err)
	}
	defer func() { _ = listener.Close() }() // Serve also closes it after successful startup.

	return b.serve(ctx, cfg, listener)
}

func (b *Bot) serve(ctx context.Context, cfg ServerConfig, listener net.Listener) error {
	if b.cfg.Mode == ModeWebhook {
		if _, err := b.api.SetWebhook(ctx, &bot.SetWebhookParams{
			URL:         strings.TrimRight(b.cfg.PublicURL, "/") + webhookPath,
			SecretToken: b.cfg.WebhookSecret,
		}); err != nil {
			return PrivateAPIError("set webhook", err)
		}
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("start bot: %w", err)
	}

	// Hold the context past SIGTERM so handlers can finish making writes and
	// enqueuing jobs until the shared shutdown budget expires.
	workCtx, cancelWork := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelWork()
	if err := startQueue(ctx, workCtx, cfg.Queue, cancelWork); err != nil {
		return err
	}
	return b.runServer(ctx, workCtx, cfg, listener, cancelWork)
}

func startQueue(ctx, workCtx context.Context, queue workQueue, cancelWork context.CancelFunc) error {
	if queue == nil {
		return nil
	}
	// During startup the same context must cancel River's database I/O. Once
	// Start succeeds, keep it alive while update handlers finish enqueuing jobs.
	stopBridge := context.AfterFunc(ctx, cancelWork)
	err := queue.Start(workCtx)
	stopBridge()
	if err != nil {
		return fmt.Errorf("start queue: %w", err)
	}
	if err := ctx.Err(); err != nil {
		stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
		defer cancel()
		return errors.Join(fmt.Errorf("start queue: %w", err), queue.Stop(stopCtx))
	}
	return nil
}

func (b *Bot) runServer(ctx, workCtx context.Context, cfg ServerConfig, listener net.Listener, cancelWork context.CancelFunc) error {
	intakeCtx, cancelIntake := context.WithCancel(ctx)
	defer cancelIntake()
	inbox := newUpdateInbox()
	guard := newIntakeGuard(cfg.Intake, b.log)
	srv := b.server(intakeCtx, cfg, inbox, guard)
	pollDone := b.startIntake(intakeCtx, inbox, guard)
	updatesDone := inbox.start(workCtx, b.api.ProcessUpdate)

	serverDone := make(chan error, 1)
	go func() { serverDone <- srv.Serve(listener) }()
	b.log.InfoContext(ctx, "bot started", "addr", listener.Addr(), "env", cfg.Env, "mode", b.cfg.Mode)

	var serveErr error
	var serveReturned bool
	select {
	case serveErr = <-serverDone:
		serveReturned = true
	case <-ctx.Done():
	}
	cancelIntake()
	inbox.close()
	b.log.InfoContext(workCtx, "shutting down")

	shutdownErr := shutdown(workCtx, shutdownTasks{
		server: srv, pollDone: pollDone, updatesDone: updatesDone, queue: cfg.Queue, intake: guard,
	}, cancelWork)
	if !serveReturned {
		serveErr = <-serverDone
	}
	return errors.Join(listenerError(serveErr), shutdownErr)
}

func (b *Bot) server(intakeCtx context.Context, cfg ServerConfig, inbox *updateInbox, guard *intakeGuard) *http.Server {
	mux := cfg.Mux
	if mux == nil {
		mux = http.NewServeMux()
	}
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		b.writeProbeOK(w)
	})
	// Readiness ignores the intake lock: a new replica must become ready while
	// the old one still holds it, or a rolling deploy would never finish.
	mux.HandleFunc("GET /readyz", b.readiness(intakeCtx, cfg))
	if b.cfg.Mode == ModeWebhook {
		receive := b.receiveWebhook(intakeCtx, inbox)
		if guard != nil {
			receive = b.ownedWebhook(intakeCtx, guard, inbox)
		}
		mux.HandleFunc("POST "+webhookPath, webhookHandler(b.cfg.WebhookSecret, receive))
	}
	return &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
	}
}

func (b *Bot) readiness(intakeCtx context.Context, cfg ServerConfig) http.HandlerFunc {
	// Read the lifecycle channel only after Start, before the HTTP handlers run.
	var stopped <-chan struct{}
	if cfg.Queue != nil {
		stopped = cfg.Queue.Stopped()
	}
	accepting := func() bool {
		if intakeCtx.Err() != nil || (cfg.Queue != nil && stopped == nil) {
			return false
		}
		select {
		case <-stopped:
			return false
		default:
			return true
		}
	}
	return func(w http.ResponseWriter, r *http.Request) {
		if !accepting() {
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		if cfg.DB != nil {
			ctx, cancel := context.WithTimeout(r.Context(), readinessTimeout)
			defer cancel()
			stop := context.AfterFunc(intakeCtx, cancel)
			defer stop()
			if err := cfg.DB.Ping(ctx); err != nil || ctx.Err() != nil {
				http.Error(w, "not ready", http.StatusServiceUnavailable)
				return
			}
		}
		// Intake or the queue may have stopped during the database round trip.
		if !accepting() || r.Context().Err() != nil {
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		b.writeProbeOK(w)
	}
}

func (b *Bot) writeProbeOK(w http.ResponseWriter) {
	if _, err := w.Write([]byte("ok")); err != nil {
		logErrorKind(b.log, "write probe response", err)
	}
}

func listenerError(err error) error {
	if err == nil || errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return fmt.Errorf("listen and serve: %w", err)
}

type shutdownTasks struct {
	server      *http.Server
	pollDone    <-chan struct{}
	updatesDone <-chan struct{}
	queue       workQueue
	intake      *intakeGuard
}

func shutdown(ctx context.Context, tasks shutdownTasks, cancelWork context.CancelFunc) error {
	ctx, cancel := context.WithTimeout(ctx, shutdownTimeout)
	defer cancel()
	force := context.AfterFunc(ctx, cancelWork)
	defer force()
	httpDone := make(chan error, 1)
	go func() {
		err := tasks.server.Shutdown(ctx)
		if err != nil {
			err = errors.Join(err, tasks.server.Close())
		}
		httpDone <- err
	}()

	err := errors.Join(waitDone(ctx, tasks.pollDone), waitDone(ctx, tasks.updatesDone))
	if tasks.intake != nil {
		// Only now may a successor take updates: the accepted ones are handled.
		err = errors.Join(err, tasks.intake.release(ctx))
	}
	if tasks.queue != nil {
		err = errors.Join(err, tasks.queue.Stop(ctx))
	}
	return errors.Join(err, <-httpDone)
}

func waitDone(ctx context.Context, done <-chan struct{}) error {
	select {
	case <-done:
		return nil
	default:
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("drain: %w", ctx.Err())
	}
}

// SDK errors may contain the raw body of an update or API response at any layer.
func logErrorKind(log *slog.Logger, message string, err error) {
	log.Error(message, "kind", errorKind(err))
}

func errorKind(err error) string {
	for errors.Unwrap(err) != nil {
		err = errors.Unwrap(err)
	}
	return fmt.Sprintf("%T", err)
}

type telegramAPIError struct {
	op    string
	cause error
}

func (e telegramAPIError) Error() string { return e.op + ": " + errorKind(e.cause) }
func (e telegramAPIError) Unwrap() error { return e.cause }

// PrivateAPIError keeps the SDK error as a cause but omits its payload from logs.
func PrivateAPIError(op string, err error) error {
	return telegramAPIError{op: op, cause: err}
}
