package tg

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

// Mode selects how the bot receives updates from Telegram.
type Mode string

// Receive modes: long polling locally, webhook in production.
const (
	ModePolling Mode = "polling"
	ModeWebhook Mode = "webhook"
)

// MaxFileBytes is the Bot API download limit for a file (20 MB).
const MaxFileBytes = 20 << 20

const downloadWait = 30 * time.Second

// ErrFileTooLarge means the file is above the Bot API download limit (20 MB).
var ErrFileTooLarge = errors.New("tg: file exceeds download limit")

// Config carries the Telegram settings resolved from the environment.
type Config struct {
	Token         string
	Mode          Mode
	PublicURL     string // base URL for the webhook, webhook mode only
	WebhookSecret string // shared secret proving a request came from Telegram
	// Unbounded reports updates whose handler runs without the handler timeout
	// (nil: none). Only for long jobs that are paced and capped by their own logic.
	Unbounded   func(*models.Update) bool
	GroupNotice string // sent once when the bot is used in a group, before it leaves
	// FeedbackChatID is a group the bot stays in to read the team's replies; zero
	// means none.
	FeedbackChatID int64
}

// Bot wraps the go-telegram client: it owns the lifecycle (polling or webhook,
// middleware, command menu) and file downloads. A bot adapter adds its handlers
// and sends messages with the client from Client.
type Bot struct {
	albums       sync.WaitGroup
	resetDialogs func()
	api          *bot.Bot
	cfg          Config
	http         *http.Client
	log          *slog.Logger
}

// New builds the bot, installs the common middleware (panic recovery, handler
// timeout, private-only filter, update logging, user upsert). The adapter adds its
// handlers afterwards through Client. New does not call Telegram.
//
// A nil users makes a bot without accounts: nobody is looked up or stored, no
// update is dropped for want of a store, and UserIDFromContext finds no id. The
// rest of the middleware is the same.
func New(cfg Config, users Users, log *slog.Logger, opts ...bot.Option) (*Bot, error) {
	middleware := []bot.Middleware{
		recoverPanic(log), withTimeout(HandlerTimeout, cfg.Unbounded, log),
		privateOnly(cfg.FeedbackChatID, leaveGroup(cfg.GroupNotice, log), log), logUpdate(log),
	}
	if users != nil {
		middleware = append(middleware, ensureUser(users, log))
	}
	opts = append(opts,
		// The SDK's own startup getMe would be a second, untraced call: every
		// bot checks its token with VerifyUsername, under getMeWait.
		bot.WithSkipGetMe(),
		bot.WithNotAsyncHandlers(),
		bot.WithErrorsHandler(func(err error) { logErrorKind(log, "telegram sdk error", err) }),
		bot.WithMiddlewares(middleware...),
		// Unmatched updates are already logged by the middleware; stay silent.
		bot.WithDefaultHandler(func(context.Context, *bot.Bot, *models.Update) {}),
	)
	api, err := bot.New(cfg.Token, opts...)
	if err != nil {
		return nil, PrivateAPIError("new telegram bot", err)
	}

	return &Bot{api: api, cfg: cfg, http: &http.Client{Timeout: downloadWait}, log: log}, nil
}

// Client is the underlying go-telegram client, for adapters that send messages
// outside an update handler (e.g. upload notices, the OAuth return).
func (b *Bot) Client() *bot.Bot { return b.api }

// SetCommands publishes the bot's command menu (setMyCommands). Called once at
// startup so the menu is defined in code, the same for dev and prod.
func (b *Bot) SetCommands(ctx context.Context, commands []models.BotCommand) error {
	if len(commands) == 0 {
		return nil
	}
	start := time.Now()
	_, err := b.api.SetMyCommands(ctx, &bot.SetMyCommandsParams{Commands: commands})
	TraceAPI(ctx, b.log, "setMyCommands", start)
	if err != nil {
		return PrivateAPIError("set my commands", err)
	}
	return nil
}

// Download fetches a Telegram file's bytes and content type by file_id, capped
// at the Bot API's 20 MB download limit; a larger file returns ErrFileTooLarge.
func (b *Bot) Download(ctx context.Context, fileID string) ([]byte, string, error) {
	return b.DownloadLimited(ctx, fileID, MaxFileBytes)
}

// DownloadLimited caps the actual response at the remaining aggregate budget.
func (b *Bot) DownloadLimited(ctx context.Context, fileID string, limit int) (data []byte, mime string, err error) {
	limit = min(limit, MaxFileBytes)
	if limit <= 0 {
		return nil, "", ErrFileTooLarge
	}
	start := time.Now()
	defer func() { b.trace(ctx, "getFile+download", start, err) }()

	ctx, cancel := context.WithTimeout(ctx, downloadWait)
	defer cancel()

	file, err := b.api.GetFile(ctx, &bot.GetFileParams{FileID: fileID})
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "too big") {
			return nil, "", ErrFileTooLarge
		}
		if !IsRefusal(err) { // the SDK quotes an answer it cannot decode, file id and path in it
			err = PrivateAPIError("getFile", err)
		}
		return nil, "", fmt.Errorf("get file: %w", err)
	}
	if file.FileSize > int64(limit) {
		return nil, "", ErrFileTooLarge
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.api.FileDownloadLink(file), nil)
	if err != nil {
		return nil, "", fmt.Errorf("build download request: %w", err)
	}
	resp, err := b.http.Do(req)
	if err != nil {
		// The download URL embeds the bot token and the file path: keep the cause without it.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, "", fmt.Errorf("download file: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("download file: status %d", resp.StatusCode)
	}

	data, err = io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil {
		return nil, "", fmt.Errorf("read file: %w", err)
	}
	if len(data) > limit {
		return nil, "", ErrFileTooLarge
	}
	return data, resp.Header.Get("Content-Type"), nil
}

// trace logs one Telegram API call at Debug: the method and timing, never
// the payload, URL or token.
func (b *Bot) trace(ctx context.Context, op string, start time.Time, err error) {
	attrs := []any{"op", op, "duration_ms", time.Since(start).Milliseconds()}
	if err != nil {
		attrs = append(attrs, "err", err)
	}
	b.log.DebugContext(ctx, "telegram api", attrs...)
}
