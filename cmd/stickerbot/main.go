package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/platform/config"
	"github.com/alexe0110/most-app/internal/platform/db"
	"github.com/alexe0110/most-app/internal/platform/logging"
	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/imaging"
	"github.com/alexe0110/most-app/internal/stickerbot/postgres"
	"github.com/alexe0110/most-app/internal/stickerbot/telegram"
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

	migration, err := config.MigrationMode(args, "stickerbot")
	if err != nil {
		return err
	}
	if migration {
		return migrations.Run(ctx, migrations.Stickerbot(), revision)
	}

	cfg, err := config.LoadStickers()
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
	if err := migrations.Stickerbot().Prepare(ctx, pool, log, cfg.MigrateOnStart); err != nil {
		return err
	}

	tgbot, stars, err := wire(ctx, cfg, pool, log)
	if err != nil {
		return err
	}

	if err := tgbot.SetCommands(ctx, telegram.Commands()); err != nil {
		log.Error("set bot commands", "err", err) // not fatal
	}

	// The watch writes through the pool, so run waits for it before the
	// deferred pool.Close; it stops once Serve returns.
	watchCtx, stopWatch := context.WithCancel(ctx)
	var watch sync.WaitGroup
	defer watch.Wait()
	defer stopWatch()
	watch.Go(func() { stars.payments.Watch(watchCtx, stars.deps, stars.next, telegram.ReconcileSchedule()) })

	srv := tg.ServerConfig{Addr: cfg.HTTPAddr, Env: cfg.Env, DB: pool}
	if cfg.IntakeGuard {
		srv.Intake = db.NewIntakeLock(pool, stickerbot.BotName, cfg.Env)
	}
	return tgbot.Serve(ctx, srv)
}

// starsLedger is what the uptime reconciliation needs to go on from where the
// startup pass stopped.
type starsLedger struct {
	payments telegram.Payments
	deps     telegram.Reconciliation
	next     int
}

func wire(ctx context.Context, cfg config.Stickers, pool *pgxpool.Pool, log *slog.Logger) (*tg.Bot, starsLedger, error) {
	users, repo := postgres.NewUsers(pool), postgres.NewRepo(pool)

	tgbot, err := tg.New(tg.Config{
		Token:          cfg.TelegramToken,
		Mode:           tg.Mode(cfg.TelegramMode),
		PublicURL:      cfg.PublicURL,
		WebhookSecret:  cfg.TelegramWebhookSecret,
		GroupNotice:    telegram.GroupNotice(),
		FeedbackChatID: cfg.FeedbackChatID,
	}, users, log)
	if err != nil {
		return nil, starsLedger{}, err
	}
	username, err := tgbot.VerifyUsername(ctx, cfg.TelegramBotUsername)
	if err != nil {
		return nil, starsLedger{}, err
	}
	api := tgbot.Client()

	payments := telegram.NewPayments(api, log)
	svc := stickerbot.NewService(stickerbot.Ports{
		Media:     admission.New(cfg.MediaSlots, log, nil),
		Repo:      repo,
		Files:     telegram.Files{D: tgbot},
		Converter: imaging.Converter{},
		Sets:      telegram.NewSets(api, log),
		Payments:  payments,
		Feedback:  postgres.NewFeedback(pool),
	}, username, stickerbot.Titles{Stickers: telegram.TitleStickers, Mosaic: telegram.TitleMosaic},
		stickerbot.WithLogger(log))
	tgbot.OnIntakeStart(telegram.Register(api, telegram.Deps{
		AlbumTimer: tgbot.AfterFunc,
		Log:        log, Svc: svc, Support: cfg.Support, FeedbackChatID: cfg.FeedbackChatID,
		AdminTgID: cfg.AdminTgID, MosaicMessage: cfg.MosaicMessage,
	}))
	stars := starsLedger{payments: payments, deps: telegram.Reconciliation{Users: users, Repo: repo, Service: svc}}
	pass, err := payments.Reconcile(ctx, stars.deps, 0)
	if err != nil {
		return nil, starsLedger{}, fmt.Errorf("reconcile stars: %w", err)
	}
	pass.Log(ctx, log)
	stars.next = pass.Next
	return tgbot, stars, nil
}
