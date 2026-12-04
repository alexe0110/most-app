// Main package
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
	"github.com/alexe0110/most-app/internal/platform/gdrive"
	"github.com/alexe0110/most-app/internal/platform/jobs"
	"github.com/alexe0110/most-app/internal/platform/logging"
	"github.com/alexe0110/most-app/internal/platform/oauth"
	"github.com/alexe0110/most-app/internal/platform/tg"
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

	if err := db.Migrate(ctx, cfg.DatabaseURL); err != nil {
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
	// oauth.Service and docsbot.Service need each other: the service checks the
	// storage connection through oauth, and oauth notifies the user through the
	// service when storage connects. The closure reads svc and oauthSvc only when a
	// user connects cloud storage, which cannot happen before startup finishes.
	var (
		svc      *docsbot.Service
		oauthSvc *oauth.Service
	)
	oauthSvc, err = oauth.New(oauth.Config{
		ClientID:     cfg.GoogleClientID,
		ClientSecret: cfg.GoogleClientSecret,
		TokenEncKey:  cfg.TokenEncKey,
		PublicURL:    cfg.PublicURL,
		BotURL:       botURL(cfg.TelegramBotUsername),
	}, oauth.Google(), oauthStore, func(ctx context.Context, userID, provider string) error {
		return telegram.NotifyConnected(tgbot, users, svc, log,
			telegram.WithConnectSettings(settingsMsgs, svc, oauthSvc), telegram.WithConnectBot(cfg.TelegramBotUsername, privacyURL, cfg.DriveRootFolder))(ctx, userID, provider)
	}, log)
	if err != nil {
		return fmt.Errorf("new oauth service: %w", err)
	}

	gdriveSvc := gdrive.New(gdriveClients{oauth: oauthSvc}, folders, gdrive.WithLogger(log), gdrive.WithRootFolder(cfg.DriveRootFolder))
	storages := docsbot.Storages{docsbot.ProviderGoogle: gdriveStorage{oauth: oauthSvc, gd: gdriveSvc}}
	svc = docsbot.NewService(docsbot.Ports{
		Repo: documents, Storages: storages, Files: tgFiles{bot: tgbot}, Uploads: documents, Jobs: jobQueue,
		Folders: folders, Status: statusMessages, Syncs: documents, Events: events, Feedback: postgres.NewFeedback(pool),
	}, docsbot.WithPageCounter(pageCounter{}), docsbot.WithLogger(log))

	telegram.Register(tgbot.Client(), telegram.Deps{Log: log, Svc: svc, Auth: oauthSvc, Files: tgbot},
		telegram.WithRenames(renames), telegram.WithSettingsMessages(settingsMsgs), telegram.WithDriveFolder(cfg.DriveRootFolder), telegram.WithBotUsername(cfg.TelegramBotUsername), telegram.WithPrivacyURL(privacyURL), telegram.WithFeedbackChat(cfg.FeedbackChatID))
	notifier := telegram.NewNotifier(tgbot, users, oauthSvc, svc, log, telegram.WithNotifierRenames(renames))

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
	mux.HandleFunc("GET "+oauthSvc.CallbackPath(), oauthSvc.Callback())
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

// gdriveClients adapts oauth.Service to gdrive.Clients, fixing the bot to docsbot.BotName.
type gdriveClients struct{ oauth *oauth.Service }

func (c gdriveClients) Client(ctx context.Context, userID string) (*http.Client, error) {
	return c.oauth.Client(ctx, userID, docsbot.BotName)
}

// gdriveStorage implements docsbot.Storage over oauth (connection) and gdrive (upload).
type gdriveStorage struct {
	oauth *oauth.Service
	gd    *gdrive.Service
}

func (d gdriveStorage) Connected(ctx context.Context, user docsbot.UserID) (bool, error) {
	return d.oauth.Connected(ctx, string(user), docsbot.BotName)
}

func (d gdriveStorage) Upload(ctx context.Context, user docsbot.UserID, in docsbot.StorageUpload) (docsbot.RemoteFile, error) {
	f, err := d.gd.Upload(ctx, string(user), gdrive.Upload{
		CacheKey:   string(in.Category),
		FolderName: in.Category.FolderName(),
		Name:       in.Name,
		MIME:       in.MIME,
		Data:       in.Data,
		DocID:      in.DocID,
	})
	if err != nil {
		return docsbot.RemoteFile{}, storageErr(err)
	}
	return docsbot.RemoteFile{ID: f.ID}, nil
}

func (d gdriveStorage) Place(ctx context.Context, user docsbot.UserID, remoteID string, cat docsbot.Category, name string) (string, error) {
	id, err := d.gd.Place(ctx, string(user), remoteID, gdrive.Placement{CacheKey: string(cat), FolderName: cat.FolderName(), Name: name})
	if err != nil {
		return "", storageErr(err)
	}
	return id, nil
}

func (d gdriveStorage) Trash(ctx context.Context, user docsbot.UserID, remoteID string) error {
	return storageErr(d.gd.Trash(ctx, string(user), remoteID))
}

func (d gdriveStorage) FileExists(ctx context.Context, user docsbot.UserID, remoteID string) (bool, error) {
	ok, err := d.gd.Exists(ctx, string(user), remoteID)
	return ok, storageErr(err)
}

func (d gdriveStorage) Replace(ctx context.Context, user docsbot.UserID, remoteID, mime string, data []byte) error {
	return storageErr(d.gd.Replace(ctx, string(user), remoteID, mime, data))
}

// pageCounter counts PDF pages for the domain over platform/convert.
type pageCounter struct{}

func (pageCounter) PageCount(ctx context.Context, data []byte) (int, error) {
	return convert.PageCount(ctx, data)
}

// storageErr translates gdrive and oauth errors into domain errors; others pass through.
func storageErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, gdrive.ErrAccessRevoked), errors.Is(err, oauth.ErrAccessRevoked):
		return docsbot.ErrStorageRevoked
	case errors.Is(err, gdrive.ErrAccessDisconnected), errors.Is(err, oauth.ErrAccessDisconnected):
		return docsbot.ErrStorageDisconnected
	case errors.Is(err, gdrive.ErrStorageFull):
		return docsbot.ErrStorageFull
	case errors.Is(err, gdrive.ErrFileNotFound):
		return docsbot.ErrRemoteMissing
	}
	return err
}

// Revoke best-effort revokes the user's Drive access at Google and marks the
// integration revoked locally even if Google is unreachable.
func (d gdriveStorage) Revoke(ctx context.Context, user docsbot.UserID) error {
	return d.oauth.RevokeBestEffort(ctx, string(user), docsbot.BotName)
}

// Disconnect handles the user turning Drive off: best-effort revoke at Google
// and mark the integration disconnected (not revoked) locally.
func (d gdriveStorage) Disconnect(ctx context.Context, user docsbot.UserID) error {
	return d.oauth.DisconnectBestEffort(ctx, string(user), docsbot.BotName)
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
