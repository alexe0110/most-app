// Package config loads application settings from environment variables.
package config

import (
	"fmt"
	"os"
	"strconv"

	"github.com/alexe0110/most-app/internal/platform/gdrive"
)

// Config holds all application settings.
type Config struct {
	Env         string // dev | prod
	LogLevel    string // debug | info | warn | error
	HTTPAddr    string // listen address, e.g. ":8080"
	DatabaseURL string // Postgres DSN

	// Telegram
	TelegramToken         string // bot API token, required
	TelegramMode          string // polling | webhook
	TelegramWebhookSecret string // X-Telegram-Bot-Api-Secret-Token, required in webhook mode
	TelegramBotUsername   string // bot @username, for the post-OAuth redirect

	// PublicURL is the base for the webhook and the OAuth callback. Defaults to
	// http://localhost:8080 in dev; required in prod.
	PublicURL string

	// Google OAuth
	GoogleClientID     string // required
	GoogleClientSecret string // required
	TokenEncKey        string // base64-encoded 32-byte key, required

	DriveRootFolder string // Drive root folder name, default gdrive.DefaultRootFolder

	// Yandex OAuth: both empty turns Yandex Disk off, see YandexEnabled.
	YandexClientID     string
	YandexClientSecret string

	// FeedbackChatID is the chat that receives user feedback and where replies are
	// written: a private chat or a group. Zero disables feedback.
	FeedbackChatID int64
}

// Load reads settings from env, applies defaults and validates them.
func Load() (Config, error) {
	env := getenv("APP_ENV", "dev")

	publicURL := os.Getenv("PUBLIC_URL")
	if publicURL == "" && env == "dev" {
		publicURL = "http://localhost:8080"
	}

	feedbackChatID, err := parseFeedbackChatID(os.Getenv("FEEDBACK_CHAT_ID"))
	if err != nil {
		return Config{}, err
	}

	cfg := Config{
		Env:         env,
		LogLevel:    getenv("LOG_LEVEL", "info"),
		HTTPAddr:    ":" + getenv("PORT", "8080"),
		DatabaseURL: getenv("DATABASE_URL", "postgres://most:most@localhost:5432/most?sslmode=disable"),

		DriveRootFolder: getenv("DRIVE_ROOT_FOLDER", gdrive.DefaultRootFolder),

		TelegramToken:         os.Getenv("TELEGRAM_TOKEN"),
		TelegramMode:          getenv("TELEGRAM_MODE", "polling"),
		TelegramWebhookSecret: os.Getenv("TELEGRAM_WEBHOOK_SECRET"),
		TelegramBotUsername:   os.Getenv("TELEGRAM_BOT_USERNAME"),

		PublicURL: publicURL,

		GoogleClientID:     os.Getenv("GOOGLE_CLIENT_ID"),
		GoogleClientSecret: os.Getenv("GOOGLE_CLIENT_SECRET"),
		TokenEncKey:        os.Getenv("TOKEN_ENC_KEY"),

		YandexClientID:     os.Getenv("YANDEX_CLIENT_ID"),
		YandexClientSecret: os.Getenv("YANDEX_CLIENT_SECRET"),

		FeedbackChatID: feedbackChatID,
	}

	if err := cfg.validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c Config) validate() error {
	switch c.Env {
	case "dev", "prod":
	default:
		return fmt.Errorf("APP_ENV: unknown value %q", c.Env)
	}

	switch c.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("LOG_LEVEL: unknown value %q", c.LogLevel)
	}

	if c.DatabaseURL == "" {
		return fmt.Errorf("DATABASE_URL: must not be empty")
	}

	if c.TelegramToken == "" {
		return fmt.Errorf("TELEGRAM_TOKEN: must not be empty")
	}

	switch c.TelegramMode {
	case "polling":
	case "webhook":
		if c.TelegramWebhookSecret == "" {
			return fmt.Errorf("TELEGRAM_WEBHOOK_SECRET: required when TELEGRAM_MODE=webhook")
		}
	default:
		return fmt.Errorf("TELEGRAM_MODE: unknown value %q", c.TelegramMode)
	}

	// PublicURL has a dev default; in prod it must be set explicitly.
	if c.Env == "prod" && c.PublicURL == "" {
		return fmt.Errorf("PUBLIC_URL: required in prod")
	}

	if c.GoogleClientID == "" {
		return fmt.Errorf("GOOGLE_CLIENT_ID: must not be empty")
	}
	if c.GoogleClientSecret == "" {
		return fmt.Errorf("GOOGLE_CLIENT_SECRET: must not be empty")
	}
	if c.TokenEncKey == "" {
		return fmt.Errorf("TOKEN_ENC_KEY: must not be empty")
	}
	if (c.YandexClientID == "") != (c.YandexClientSecret == "") {
		return fmt.Errorf("YANDEX_CLIENT_ID, YANDEX_CLIENT_SECRET: set both or neither")
	}

	return nil
}

// YandexEnabled reports whether Yandex Disk is configured; without it the bot
// offers Google Drive only.
func (c Config) YandexEnabled() bool { return c.YandexClientID != "" }

// parseFeedbackChatID reads FEEDBACK_CHAT_ID; empty means feedback is off.
func parseFeedbackChatID(raw string) (int64, error) {
	if raw == "" {
		return 0, nil
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("FEEDBACK_CHAT_ID: not a number")
	}
	return id, nil
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
