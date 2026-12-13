package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // zone database for images without /usr/share/zoneinfo

	"github.com/riverqueue/river"

	"github.com/alexe0110/most-app/internal/docsbot"
	docjobs "github.com/alexe0110/most-app/internal/docsbot/jobs"
	"github.com/alexe0110/most-app/internal/docsbot/postgres"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
	"github.com/alexe0110/most-app/internal/docsbot/web"
	"github.com/alexe0110/most-app/internal/platform/config"
	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/db"
	"github.com/alexe0110/most-app/internal/platform/jobs"
	"github.com/alexe0110/most-app/internal/platform/logging"
	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/migrations"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log := logging.New(cfg.LogLevel)

	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	set := migrations.Docsbot()
	if err := db.Migrate(ctx, cfg.DatabaseURL, set.FS, set.Table); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	if err := jobs.Migrate(ctx, pool); err != nil {
		return fmt.Errorf("migrate river: %w", err)
	}
	log.Info("migrations applied")

	// The inserter only enqueues, so the repositories can hold it before the
	// workers exist; the working client is built last, once the service is ready.
	inserter, err := jobs.NewInserter(pool, log)
	if err != nil {
		return err
	}
	// Passing jobQueue to NewDocuments is also the compile-time check that it
	// satisfies postgres.JobInserter (postgres cannot import the jobs adapter).
	jobQueue := docjobs.NewQueue(inserter)
	documents := postgres.NewDocuments(pool, jobQueue)
	statusMessages := postgres.NewStatusMessages(pool)
	users := postgres.NewUsers(pool)
	oauthStore := postgres.NewOAuthStore(pool)
	folders := postgres.NewFolderCache(pool)
	events := postgres.NewEvents(pool)

	tgbot, err := tg.New(tg.Config{
		Token:         cfg.TelegramToken,
		Mode:          tg.Mode(cfg.TelegramMode),
		PublicURL:     cfg.PublicURL,
		WebhookSecret: cfg.TelegramWebhookSecret,
		GroupNotice:   telegram.GroupNotice(),
		Unbounded:     telegram.IsExport,

		FeedbackChatID: cfg.FeedbackChatID,
	}, users, log)
	if err != nil {
		return err
	}

	// Same path the web package serves; it keeps its path constants private.
	privacyURL := strings.TrimRight(cfg.PublicURL, "/") + "/privacy"

	renames := telegram.NewRenames()               // shared by the bot handlers and the notifier
	settingsMsgs := telegram.NewSettingsMessages() // shared by the /settings handlers and the connect callback
	// The OAuth services and docsbot.Service need each other: the service checks
	// the storage connection through oauth, and oauth notifies the user through
	// the service when storage connects. The closure reads svc and auth only when
	// a user connects cloud storage, which cannot happen before startup finishes.
	var (
		svc  *docsbot.Service
		auth chosenAuth
	)
	cl, err := newClouds(cfg, cloudDeps{
		store:   oauthStore,
		folders: folders,
		onConnected: func(ctx context.Context, userID, provider string) error {
			return telegram.NotifyConnected(tgbot, users, svc, log,
				telegram.WithConnectSettings(settingsMsgs, svc, auth), telegram.WithConnectBot(cfg.TelegramBotUsername, privacyURL, telegram.ConnectClouds(cfg.YandexEnabled())))(ctx, userID, provider)
		},
		log: log,
	})
	if err != nil {
		return err
	}
	auth = cl.auth(documents)
	svc = docsbot.NewService(docsbot.Ports{
		Repo: documents, Storages: cl.storages, Files: tgFiles{bot: tgbot}, Uploads: documents, Jobs: jobQueue,
		Folders: folders, Status: statusMessages, Syncs: documents, Events: events, Feedback: postgres.NewFeedback(pool),
	}, docsbot.WithPageCounter(pageCounter{}), docsbot.WithLogger(log))

	tgOpts := []telegram.Option{telegram.WithRenames(renames), telegram.WithSettingsMessages(settingsMsgs), telegram.WithDriveFolder(cfg.DriveRootFolder), telegram.WithBotUsername(cfg.TelegramBotUsername), telegram.WithPrivacyURL(privacyURL), telegram.WithFeedbackChat(cfg.FeedbackChatID), telegram.WithConnectAuth(cl.google)}
	notifierOpts := []telegram.NotifierOption{telegram.WithNotifierRenames(renames)}
	if cl.yandex != nil { // a nil *oauth.Service would make a non-nil Authorizer
		tgOpts = append(tgOpts, telegram.WithYandex(cl.yandex, yandexAppFolder))
		notifierOpts = append(notifierOpts, telegram.WithNotifierYandexFolder(yandexAppFolder))
	}
	telegram.Register(tgbot.Client(), telegram.Deps{Log: log, Svc: svc, Auth: auth, Files: tgbot}, tgOpts...)
	notifier := telegram.NewNotifier(tgbot, users, auth, svc, log, notifierOpts...)

	workers := river.NewWorkers()
	purge := jobs.RegisterPurgeUsers(workers, pool, log)
	purgeStates := jobs.RegisterPurgeOAuthStates(workers, pool, log)
	docjobs.RegisterUploadDocument(workers, log, svc, notifier)
	docjobs.RegisterStorageSync(workers, log, svc, notifier)
	docjobs.RegisterStorageTrash(workers, log, svc, notifier)
	sweepPeriodic := docjobs.RegisterSweepUploads(workers, log, svc, notifier)
	purgePendingPeriodic := docjobs.RegisterPurgePending(workers, log, svc)
	queue, err := jobs.New(pool, log, workers, map[string]river.QueueConfig{docjobs.UploadQueue: {MaxWorkers: 1}}, purge, purgeStates, sweepPeriodic, purgePendingPeriodic) // started below
	if err != nil {
		return err
	}
	if err := tgbot.SetCommands(ctx, telegram.Commands()); err != nil {
		log.Error("set bot commands", "err", err) // not fatal
	}

	pages, err := web.New()
	if err != nil {
		return fmt.Errorf("new web pages: %w", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	cl.registerCallbacks(mux)
	pages.RegisterRoutes(mux)
	tgbot.RegisterRoutes(mux) // webhook route; no-op in polling mode
	srv := &http.Server{Addr: cfg.HTTPAddr, Handler: mux}

	if err := queue.Start(ctx); err != nil {
		return fmt.Errorf("start queue: %w", err)
	}
	log.Info("job queue started")

	go func() {
		log.Info("server started", "addr", cfg.HTTPAddr, "env", cfg.Env)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("server failed", "err", err)
			stop()
		}
	}()

	botDone := make(chan struct{})
	go func() {
		defer close(botDone)
		if err := tgbot.Run(ctx); err != nil {
			log.Error("telegram bot failed", "err", err)
			stop()
		}
	}()
	log.Info("telegram bot started", "mode", cfg.TelegramMode)

	<-ctx.Done()
	log.Info("shutting down")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Stop intake first, then drain the workers, both within the same budget.
	srvErr := srv.Shutdown(shutdownCtx)
	queueErr := queue.Stop(shutdownCtx)
	// The bot loop exits once ctx is cancelled; wait for it within the budget.
	select {
	case <-botDone:
	case <-shutdownCtx.Done():
	}
	return errors.Join(srvErr, queueErr)
}

// botURL builds the t.me deep link the user is redirected to after OAuth.
func botURL(username string) string {
	if username == "" {
		return "https://t.me"
	}
	return "https://t.me/" + username
}

// pageCounter counts PDF pages for the domain over platform/convert.
type pageCounter struct{}

func (pageCounter) PageCount(ctx context.Context, data []byte) (int, error) {
	return convert.PageCount(ctx, data)
}

// tgFiles implements docsbot.FileSource over the Telegram bot.
type tgFiles struct{ bot *tg.Bot }

func (f tgFiles) Download(ctx context.Context, fileID string) ([]byte, string, error) {
	data, mime, err := f.bot.Download(ctx, fileID)
	if errors.Is(err, tg.ErrFileTooLarge) {
		return nil, "", docsbot.ErrFileTooLarge
	}
	if err != nil {
		return nil, "", err
	}
	return data, mime, nil
}
