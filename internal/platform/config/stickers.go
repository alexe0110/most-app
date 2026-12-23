package config

import (
	"fmt"
	"os"
	"strconv"
)

// Stickers holds the settings of Most Stickers (cmd/stickerbot). It reads the
// same common variables as Config; each bot is its own service with its own
// environment.
type Stickers struct {
	Env            string // dev | prod
	LogLevel       string // debug | info | warn | error
	HTTPAddr       string // listen address, ":" + PORT
	DatabaseURL    string // Postgres DSN
	MediaSlots     int    // heavy media operations per process
	MigrateOnStart bool   // apply schema migrations at runtime startup
	IntakeGuard    bool   // off | advisory: one replica at a time takes Telegram updates, under a PostgreSQL advisory lock

	TelegramToken         string // bot API token, required
	TelegramMode          string // polling | webhook
	TelegramWebhookSecret string // required in webhook mode
	// TelegramBotUsername is the bot username, optional: startup checks it
	// against getMe and takes getMe's when empty. It ends every sticker set
	// name ("..._by_<bot>").
	TelegramBotUsername string

	// PublicURL is the base for the webhook.
	PublicURL string

	// Support is the non-personal fallback support contact, an email or a
	// support channel, never a staff member's account: shown when the support
	// chat is not set or a request could not reach it. The code cannot check it.
	Support string
	// FeedbackChatID is the support chat of /feedback and /paysupport, where
	// staff replies are written: a private chat or a group. Zero turns sending
	// requests off.
	FeedbackChatID int64
	// AdminTgID is the Telegram user who may refund payments; zero: nobody.
	AdminTgID int64
	// MosaicMessage also sends a finished mosaic as a message of custom emoji,
	// unless false. Telegram takes them only while the bot's owner has Telegram
	// Premium; otherwise the user gets the pack and is told how to use it.
	MosaicMessage bool
	// MosaicSales sells mosaics by the piece, only if true. Off, they are not
	// offered and an invoice sent earlier is refused before the charge; Pro is
	// still sold, and what was bought keeps working.
	MosaicSales bool
}

// LoadStickers reads the Most Stickers settings from env and validates them.
func LoadStickers() (Stickers, error) {
	env := getenv("APP_ENV", "dev")
	publicURL := os.Getenv("PUBLIC_URL")
	if publicURL == "" && env == "dev" {
		publicURL = devPublicURL
	}
	admin, err := optionalInt("STICKER_ADMIN_TG_ID", os.Getenv("STICKER_ADMIN_TG_ID"))
	if err != nil {
		return Stickers{}, err
	}
	mosaic, err := optionalBool("STICKER_MOSAIC_MESSAGE", getenv("STICKER_MOSAIC_MESSAGE", "true"))
	if err != nil {
		return Stickers{}, err
	}
	sales, err := optionalBool("STICKER_MOSAIC_SALES", os.Getenv("STICKER_MOSAIC_SALES"))
	if err != nil {
		return Stickers{}, err
	}
	slots, err := mediaSlots(getenv("MEDIA_SLOTS", "1"))
	if err != nil {
		return Stickers{}, err
	}
	guard, err := intakeGuard(getenv("INTAKE_GUARD", intakeGuardOff))
	if err != nil {
		return Stickers{}, err
	}
	feedbackChatID, err := parseFeedbackChatID(os.Getenv("FEEDBACK_CHAT_ID"))
	if err != nil {
		return Stickers{}, err
	}
	migrateOnStart, err := optionalBool("MIGRATE_ON_START", getenv("MIGRATE_ON_START", "true"))
	if err != nil {
		return Stickers{}, err
	}
	cfg := Stickers{
		MediaSlots:     slots,
		MigrateOnStart: migrateOnStart,
		IntakeGuard:    guard,
		Env:            env,
		LogLevel:       getenv("LOG_LEVEL", defaultLogLevel),
		HTTPAddr:       ":" + getenv("PORT", defaultPort),
		DatabaseURL:    getenv("DATABASE_URL", defaultDatabaseURL),

		TelegramToken:         os.Getenv("TELEGRAM_TOKEN"),
		TelegramMode:          getenv("TELEGRAM_MODE", defaultTelegramMode),
		TelegramWebhookSecret: os.Getenv("TELEGRAM_WEBHOOK_SECRET"),
		TelegramBotUsername:   os.Getenv("TELEGRAM_BOT_USERNAME"),

		PublicURL: publicURL,

		Support:        os.Getenv("STICKER_SUPPORT"),
		FeedbackChatID: feedbackChatID,
		AdminTgID:      admin,
		MosaicMessage:  mosaic,
		MosaicSales:    sales,
	}
	if err := cfg.validate(); err != nil {
		return Stickers{}, err
	}
	return cfg, nil
}

func (c Stickers) validate() error {
	if err := (common{
		env: c.Env, logLevel: c.LogLevel, databaseURL: c.DatabaseURL, token: c.TelegramToken,
		mode: c.TelegramMode, webhookSecret: c.TelegramWebhookSecret, publicURL: c.PublicURL,
	}).validate(); err != nil {
		return err
	}
	if c.Support == "" {
		return fmt.Errorf("STICKER_SUPPORT: must not be empty")
	}
	return nil
}

func optionalInt(key, raw string) (int64, error) {
	if raw == "" {
		return 0, nil
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%s: not a number", key)
	}
	return v, nil
}

func optionalBool(key, raw string) (bool, error) {
	if raw == "" {
		return false, nil
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("%s: not true or false", key)
	}
	return v, nil
}
