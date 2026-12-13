package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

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

	tgbot, err := tg.New(tg.Config{
		Token:         cfg.TelegramToken,
		Mode:          tg.Mode(cfg.TelegramMode),
		PublicURL:     cfg.PublicURL,
		WebhookSecret: cfg.TelegramWebhookSecret,
		GroupNotice:   telegram.GroupNotice(),
	}, postgres.NewUsers(pool), log)
	if err != nil {
		return err
	}
	api := tgbot.Client()

	svc := stickerbot.NewService(stickerbot.Ports{
		Repo:      postgres.NewRepo(pool),
		Files:     telegram.Files{D: tgbot},
		Converter: imaging.Converter{},
		Sets:      telegram.NewSets(api, log),
		Payments:  telegram.NewPayments(api, log),
	}, cfg.TelegramBotUsername, stickerbot.Titles{Stickers: telegram.TitleStickers, Mosaic: telegram.TitleMosaic},
		stickerbot.WithLogger(log))
	telegram.Register(api, telegram.Deps{
		Log: log, Svc: svc, Support: cfg.Support, AdminTgID: cfg.AdminTgID, MosaicMessage: cfg.MosaicMessage,
	})
	if err := tgbot.SetCommands(ctx, telegram.Commands()); err != nil {
		log.Error("set bot commands", "err", err) // not fatal
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	tgbot.RegisterRoutes(mux) // webhook route; no-op in polling mode
	srv := &http.Server{Addr: cfg.HTTPAddr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}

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
	srvErr := srv.Shutdown(shutdownCtx)
	select {
	case <-botDone:
	case <-shutdownCtx.Done():
	}
	return srvErr
}
