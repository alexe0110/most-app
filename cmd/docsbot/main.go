package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	_ "time/tzdata" // zone database for images without /usr/share/zoneinfo

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/alexe0110/most-app/internal/docsbot"
	docjobs "github.com/alexe0110/most-app/internal/docsbot/jobs"
	"github.com/alexe0110/most-app/internal/docsbot/postgres"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
	"github.com/alexe0110/most-app/internal/docsbot/web"
	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/platform/config"
	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/db"
	"github.com/alexe0110/most-app/internal/platform/jobs"
	"github.com/alexe0110/most-app/internal/platform/logging"
	"github.com/alexe0110/most-app/internal/platform/oauth"
	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/migrations"
)

// revision is the commit the binary was built from: the Dockerfile sets it with
// -ldflags "-X main.revision=..." from the REVISION file written by CI. It is a
// package-level variable because -X can set nothing else; only the linker
// writes it. Each command keeps its own copy, since -X names a variable of
// package main. Builds without it (go run, local images) report "unknown".
var revision = "unknown"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	migration, err := config.MigrationMode(args, "docsbot")
	if err != nil {
		return err
	}
	if migration {
		return migrations.Run(ctx, migrations.Docsbot(), revision)
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log := logging.New(cfg.LogLevel)
	log.Info("starting", "revision", revision)

	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	if err := migrations.Docsbot().Prepare(ctx, pool, log, cfg.MigrateOnStart); err != nil {
		return err
	}

	app, err := wire(ctx, cfg, pool, log)
	if err != nil {
		return err
	}

	srv := tg.ServerConfig{Addr: cfg.HTTPAddr, Env: cfg.Env, DB: pool, Mux: app.mux, Queue: app.queue}
	if cfg.IntakeGuard {
		srv.Intake = db.NewIntakeLock(pool, docsbot.BotName, cfg.Env)
	}
	return serve(ctx, cfg.ProcessRole, app.bot, srv, log)
}

// serve runs the process role. A worker works the queue and answers the health
// probes only: no command menu, webhook, polling, intake lock or web routes,
// so it can run next to the intake process of the same bot and environment.
func serve(ctx context.Context, role string, bot *tg.Bot, srv tg.ServerConfig, log *slog.Logger) error {
	if role == config.RoleWorker {
		return bot.ServeWorker(ctx, srv)
	}
	if err := bot.SetCommands(ctx, telegram.Commands()); err != nil {
		log.Error("set bot commands", "err", err) // not fatal
	}
	return bot.Serve(ctx, srv)
}

type application struct {
	bot   *tg.Bot
	queue *jobs.Client
	mux   *http.ServeMux
}

func wire(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, log *slog.Logger) (application, error) {
	// The inserter only enqueues, so the repositories can hold it before the
	// workers exist; the working client is built last, once the service is ready.
	inserter, err := jobs.NewInserter(pool, log)
	if err != nil {
		return application{}, err
	}
	jobQueue := docjobs.NewQueue(inserter)
	documents := postgres.NewDocuments(pool, jobQueue)
	users := postgres.NewUsers(pool)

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
		return application{}, err
	}
	// Everything below (OAuth redirect, connect and inline texts) reads the
	// username from cfg, so it gets the one Telegram confirmed.
	cfg.TelegramBotUsername, err = tgbot.VerifyUsername(ctx, cfg.TelegramBotUsername)
	if err != nil {
		return application{}, err
	}
	if err := cfg.CheckToolsBot(); err != nil {
		return application{}, err
	}

	connections, err := wireTelegram(cfg, botDeps{
		bot: tgbot, log: log, users: users, documents: documents, queue: jobQueue, pool: pool,
	})
	if err != nil {
		return application{}, err
	}

	queue, err := wireQueue(connections, queueDeps{
		pool: pool, log: log, inserter: inserter, cloudWorkers: cfg.CloudWorkers,
		gate: docjobs.NewOwnerGate(documents.CloudLocks(), cfg.CloudWorkersPerOwner),
	})
	if err != nil {
		return application{}, err
	}

	pages, err := web.New()
	if err != nil {
		return application{}, fmt.Errorf("new web pages: %w", err)
	}

	mux := http.NewServeMux()
	connections.clouds.registerCallbacks(mux)
	pages.RegisterRoutes(mux)
	return application{bot: tgbot, queue: queue, mux: mux}, nil
}

type botDeps struct {
	bot       *tg.Bot
	log       *slog.Logger
	users     *postgres.Users
	documents *postgres.Documents
	queue     *docjobs.Queue
	pool      *pgxpool.Pool
}

type telegramConnections struct {
	svc      *docsbot.Service
	notifier *telegram.Notifier
	clouds   clouds
}

func wireTelegram(cfg config.Config, d botDeps) (telegramConnections, error) {
	// Same path the web package serves; it keeps its path constants private.
	privacyURL := strings.TrimRight(cfg.PublicURL, "/") + "/privacy"

	renames := telegram.NewRenames()               // shared by the bot handlers and the notifier
	origins := telegram.NewOrigins()               // likewise
	updating := telegram.NewUpdatingCards()        // likewise
	settingsMsgs := telegram.NewSettingsMessages() // shared by the /settings handlers and the connect callback
	// The OAuth services and docsbot.Service need each other: the service checks
	// the storage connection through oauth, and oauth notifies the user through
	// the service when storage connects. The closure reads svc and auth only when
	// a user connects cloud storage, which cannot happen before startup finishes.
	var (
		svc  *docsbot.Service
		auth chosenAuth
	)
	folders := postgres.NewFolderCache(d.pool)
	cl, err := newClouds(cfg, cloudDeps{
		store:   postgres.NewOAuthStore(d.pool, d.queue),
		locker:  d.documents.CloudLocks(),
		folders: folders,
		onConnected: func(ctx context.Context, notice oauth.Notice) error {
			return telegram.NotifyConnected(d.bot, d.users, svc, d.log,
				telegram.WithConnectSettings(settingsMsgs, svc), telegram.WithConnectBot(cfg.TelegramBotUsername, privacyURL, telegram.ConnectClouds(cfg.YandexEnabled())),
				telegram.WithConnectCustomEmoji(cfg.CustomEmoji))(ctx, notice)
		},
		log: d.log,
	})
	if err != nil {
		return telegramConnections{}, err
	}
	auth = cl.auth(d.documents)
	media := admission.New(cfg.MediaSlots, d.log, nil)
	status := postgres.NewStatusMessages(d.pool)
	svc = docsbot.NewService(docsbot.Ports{
		Media: media,
		Repo:  d.documents, Storages: cl.storages, Files: tgFiles{bot: d.bot}, Uploads: d.documents,
		Folders: folders, Status: status, Syncs: d.documents,
		Events: postgres.NewEvents(d.pool), Feedback: postgres.NewFeedback(d.pool),
		Reminders: postgres.NewReminders(d.pool, d.queue),
	}, docsbot.WithPageCounter(pageCounter{}), docsbot.WithLogger(d.log))

	tgOpts := []telegram.Option{telegram.WithRenames(renames), telegram.WithOrigins(origins), telegram.WithUpdatingCards(updating), telegram.WithSettingsMessages(settingsMsgs), telegram.WithDriveFolder(cfg.DriveRootFolder), telegram.WithBotUsername(cfg.TelegramBotUsername), telegram.WithToolsBot(cfg.ToolsBotUsername), telegram.WithPrivacyURL(privacyURL), telegram.WithFeedbackChat(cfg.FeedbackChatID), telegram.WithConnectAuth(cl.google), telegram.WithCustomEmoji(cfg.CustomEmoji)}
	notifierOpts := []telegram.NotifierOption{telegram.WithNotifierRenames(renames), telegram.WithNotifierOrigins(origins), telegram.WithNotifierUpdatingCards(updating), telegram.WithNotifierLocker(d.documents.CloudLocks()), telegram.WithNotifierCustomEmoji(cfg.CustomEmoji)}
	if cl.yandex != nil { // a nil *oauth.Service would make a non-nil Authorizer
		tgOpts = append(tgOpts, telegram.WithYandex(cl.yandex, yandexAppFolder))
		notifierOpts = append(notifierOpts, telegram.WithNotifierYandexFolder(yandexAppFolder))
	}
	tgOpts = append(tgOpts, telegram.WithAlbumTimer(d.bot.AfterFunc))
	d.bot.OnIntakeStart(telegram.Register(d.bot.Client(), telegram.Deps{Log: d.log, Svc: svc, Auth: auth, Files: d.bot, Media: media}, tgOpts...))
	notifier := telegram.NewNotifier(d.bot, telegram.NotifierDeps{
		Users: d.users, Auth: auth, Service: svc, History: status, Log: d.log,
	}, notifierOpts...)

	return telegramConnections{svc: svc, notifier: notifier, clouds: cl}, nil
}

type queueDeps struct {
	pool         *pgxpool.Pool
	log          *slog.Logger
	inserter     *jobs.Inserter
	cloudWorkers int
	gate         *docjobs.OwnerGate
}

// wireQueue registers the workers and the periodic jobs. River runs periodic
// jobs only on its elected leader, so extra worker processes do not repeat them.
func wireQueue(c telegramConnections, d queueDeps) (*jobs.Client, error) {
	workers := river.NewWorkers()
	purge := jobs.RegisterPurgeUsers(workers, d.pool, d.log)
	purgeStates := jobs.RegisterPurgeOAuthStates(workers, d.pool, d.log)
	docjobs.RegisterUploadDocument(workers, d.log, c.svc, c.notifier, d.gate)
	docjobs.RegisterStorageSync(workers, d.log, c.svc, c.notifier, d.gate)
	docjobs.RegisterStorageTrash(workers, d.log, c.svc, c.notifier, d.gate)
	docjobs.RegisterExpiryReminder(workers, d.log, c.svc, c.notifier)
	sweepPeriodic := docjobs.RegisterSweepUploads(workers, d.log, c.svc, c.notifier, d.inserter)
	purgePendingPeriodic := docjobs.RegisterPurgePending(workers, d.log, c.svc)
	// Both roles consume the reminders queue, so it is worked whichever runs.
	queues := map[string]river.QueueConfig{
		docjobs.UploadQueue:   {MaxWorkers: d.cloudWorkers},
		docjobs.ReminderQueue: docjobs.ReminderQueueConfig(),
	}
	return jobs.New(d.pool, d.log, workers, queues, purge, purgeStates, sweepPeriodic, purgePendingPeriodic)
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
