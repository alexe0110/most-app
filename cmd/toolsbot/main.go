package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/go-telegram/bot"

	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/platform/config"
	"github.com/alexe0110/most-app/internal/platform/logging"
	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/toolsbot"
	"github.com/alexe0110/most-app/internal/toolsbot/engine"
	"github.com/alexe0110/most-app/internal/toolsbot/telegram"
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

	if err := config.RuntimeMode(args, "toolsbot"); err != nil {
		return err
	}
	cfg, err := config.LoadTools()
	if err != nil {
		return err
	}
	return serve(ctx, cfg, logging.New(cfg.LogLevel))
}

// serve runs the bot until ctx ends. Nothing is changed in Telegram before the
// token has proved to be this environment's bot. opts point tests to a fake API.
func serve(ctx context.Context, cfg config.Tools, log *slog.Logger, opts ...bot.Option) error {
	log.Info("starting", "revision", revision)
	ops, err := toolsbot.ParseOperations(cfg.Operations)
	if err != nil {
		return fmt.Errorf("TOOLS_OPERATIONS: %w", err)
	}
	tgbot, err := tg.New(tg.Config{
		Token:         cfg.TelegramToken,
		Mode:          tg.Mode(cfg.TelegramMode),
		PublicURL:     cfg.PublicURL,
		WebhookSecret: cfg.TelegramWebhookSecret,
		GroupNotice:   telegram.GroupNotice(),
	}, nil, log, opts...) // nil: the bot has no accounts
	if err != nil {
		return err
	}
	if _, err := tgbot.VerifyUsername(ctx, cfg.TelegramBotUsername); err != nil {
		return err
	}
	svc := toolsbot.NewService(toolsbot.Ports{
		Files:     telegram.Files{D: tgbot},
		Converter: engine.Converter{},
		Media:     admission.New(cfg.MediaSlots, log, nil),
	}, ops)
	telegram.Register(tgbot.Client(), telegram.Deps{
		Log: log, Svc: svc, Support: cfg.Support, FilesBot: cfg.FilesBotUsername, CustomEmoji: cfg.CustomEmoji, AlbumTimer: tgbot.AfterFunc,
	})
	if err := tgbot.SetCommands(ctx, telegram.Commands()); err != nil {
		log.Error("set bot commands", "err", err) // not fatal
	}
	return tgbot.Serve(ctx, tg.ServerConfig{Addr: cfg.HTTPAddr, Env: cfg.Env})
}
