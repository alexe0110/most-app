package config

import (
	"fmt"
	"os"
	"strings"
)

// Tools holds the settings of Most Tools (cmd/toolsbot). The bot has no database
// and no accounts, so it reads nothing about them.
type Tools struct {
	Env      string // dev | prod: each environment is a Telegram bot of its own
	LogLevel string // debug | info | warn | error
	HTTPAddr string // listen address, ":" + PORT

	TelegramToken         string // bot API token, required
	TelegramMode          string // polling | webhook
	TelegramWebhookSecret string // required in webhook mode
	// TelegramBotUsername is the username of this environment's bot, required:
	// startup refuses a token that belongs to another bot. It is never taken from
	// getMe, or a swapped token would pass unnoticed.
	TelegramBotUsername string

	// FilesBotUsername is the Most Files of this environment that a result can be
	// taken to, without the @; empty hides the button. Set by hand in each
	// environment: nothing derives it or tells a dev bot from a prod one.
	FilesBotUsername string

	// PublicURL is the base for the webhook.
	PublicURL string

	CustomEmoji bool // custom emoji in texts and on buttons; false shows ordinary emoji instead

	// Operations is the comma-separated allowlist of file operations; empty turns
	// all of them off. The bot itself knows their names and checks them at startup.
	Operations string
	MediaSlots int // heavy media operations per process

	// Support is the non-personal support contact, an email or a support channel,
	// never a staff member's account: /support shows it. The code cannot check it.
	Support string
}

// LoadTools reads the Most Tools settings from env and validates them.
func LoadTools() (Tools, error) {
	slots, err := mediaSlots(getenv("MEDIA_SLOTS", "1"))
	if err != nil {
		return Tools{}, err
	}
	filesBot, err := otherBot("FILES_BOT_USERNAME", os.Getenv("FILES_BOT_USERNAME"))
	if err != nil {
		return Tools{}, err
	}
	customEmoji, err := optionalBool("CUSTOM_EMOJI", getenv("CUSTOM_EMOJI", "true"))
	if err != nil {
		return Tools{}, err
	}
	cfg := Tools{
		Env:      os.Getenv("APP_ENV"),
		LogLevel: getenv("LOG_LEVEL", defaultLogLevel),
		HTTPAddr: ":" + getenv("PORT", defaultPort),

		TelegramToken:         os.Getenv("TELEGRAM_TOKEN"),
		TelegramMode:          getenv("TELEGRAM_MODE", defaultTelegramMode),
		TelegramWebhookSecret: os.Getenv("TELEGRAM_WEBHOOK_SECRET"),
		TelegramBotUsername:   os.Getenv("TELEGRAM_BOT_USERNAME"),

		FilesBotUsername: filesBot,

		PublicURL: os.Getenv("PUBLIC_URL"),

		CustomEmoji: customEmoji,

		Operations: os.Getenv("TOOLS_OPERATIONS"),
		MediaSlots: slots,

		Support: os.Getenv("TOOLS_SUPPORT"),
	}
	if err := cfg.validate(); err != nil {
		return Tools{}, err
	}
	return cfg, nil
}

func (c Tools) validate() error {
	if c.Env == "" {
		return fmt.Errorf("APP_ENV: must not be empty")
	}
	if err := validateProcess(c.Env, c.LogLevel); err != nil {
		return err
	}
	if err := (telegram{token: c.TelegramToken, mode: c.TelegramMode, webhookSecret: c.TelegramWebhookSecret}).validate(); err != nil {
		return err
	}
	// A bare "@" names no bot, and VerifyUsername would take any for it.
	if strings.TrimPrefix(c.TelegramBotUsername, "@") == "" {
		return fmt.Errorf("TELEGRAM_BOT_USERNAME: must not be empty")
	}
	if err := notItself("FILES_BOT_USERNAME", c.FilesBotUsername, c.TelegramBotUsername); err != nil {
		return err
	}
	if c.TelegramMode == "webhook" && c.PublicURL == "" {
		return fmt.Errorf("PUBLIC_URL: required when TELEGRAM_MODE=webhook")
	}
	if strings.TrimSpace(c.Support) == "" {
		return fmt.Errorf("TOOLS_SUPPORT: must not be empty")
	}
	return nil
}
