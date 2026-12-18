package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/jackc/pgx/v5/pgxpool"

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

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := config.LoadStickers()
	if err != nil {
		return err
	}
	log := logging.New(cfg.LogLevel)

	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	set := migrations.Stickerbot()
	if err := db.Migrate(ctx, cfg.DatabaseURL, set.FS, set.Table); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	log.Info("migrations applied")

	tgbot, err := wire(ctx, cfg, pool, log)
	if err != nil {
		return err
	}

	if err := tgbot.SetCommands(ctx, telegram.Commands()); err != nil {
		log.Error("set bot commands", "err", err) // not fatal
	}

	return tgbot.Serve(ctx, tg.ServerConfig{Addr: cfg.HTTPAddr, Env: cfg.Env})
}

func wire(ctx context.Context, cfg config.Stickers, pool *pgxpool.Pool, log *slog.Logger) (*tg.Bot, error) {
	users, repo := postgres.NewUsers(pool), postgres.NewRepo(pool)

	tgbot, err := tg.New(tg.Config{
		Token:         cfg.TelegramToken,
		Mode:          tg.Mode(cfg.TelegramMode),
		PublicURL:     cfg.PublicURL,
		WebhookSecret: cfg.TelegramWebhookSecret,
		GroupNotice:   telegram.GroupNotice(),
	}, users, log)
	if err != nil {
		return nil, err
	}
	api := tgbot.Client()

	payments := telegram.NewPayments(api, log)
	svc := stickerbot.NewService(stickerbot.Ports{
		Repo:      repo,
		Files:     telegram.Files{D: tgbot},
		Converter: imaging.Converter{},
		Sets:      telegram.NewSets(api, log),
		Payments:  payments,
	}, cfg.TelegramBotUsername, stickerbot.Titles{Stickers: telegram.TitleStickers, Mosaic: telegram.TitleMosaic},
		stickerbot.WithLogger(log))
	telegram.Register(api, telegram.Deps{
		Log: log, Svc: svc, Support: cfg.Support, AdminTgID: cfg.AdminTgID, MosaicMessage: cfg.MosaicMessage,
	})
	if err := payments.Reconcile(ctx, telegram.Reconciliation{Users: users, Repo: repo, Service: svc}); err != nil {
		return nil, fmt.Errorf("reconcile stars: %w", err)
	}
	return tgbot, nil
}
