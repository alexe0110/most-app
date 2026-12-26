package config

import (
	"fmt"
	"os"
	"strconv"

	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/platform/gdrive"
)

// Config holds all application settings.
type Config struct {
	Env            string // dev | prod
	LogLevel       string // debug | info | warn | error
	HTTPAddr       string // listen address, ":" + PORT
	DatabaseURL    string // Postgres DSN
	MediaSlots     int    // heavy media operations per process
	MigrateOnStart bool   // apply schema migrations at runtime startup
	IntakeGuard    bool   // off | advisory: one replica at a time takes Telegram updates, under a PostgreSQL advisory lock
	ProcessRole    string // all | worker: worker runs only the cloud queue and health probes, without Telegram intake or web pages

	// Cloud queue capacity, bounded by maxCloudWorkers.
	CloudWorkers         int // cloud jobs (drive_upload) this process works at once
	CloudWorkersPerOwner int // cloud jobs of one user running at once across all processes

	// Telegram
	TelegramToken         string // bot API token, required
	TelegramMode          string // polling | webhook
	TelegramWebhookSecret string // X-Telegram-Bot-Api-Secret-Token, required in webhook mode
	TelegramBotUsername   string // bot username, optional: checked against getMe at startup, empty takes getMe's

	// ToolsBotUsername is the Most Tools of this environment that Most Files offers
	// for one-off work, without the @; empty turns every offer off. Set by hand in
	// each environment: nothing derives it or tells a dev bot from a prod one.
	ToolsBotUsername string

	// PublicURL is the base for the webhook and the OAuth callback.
	PublicURL string

	// Google OAuth
	GoogleClientID     string // required
	GoogleClientSecret string // required
	TokenEncKey        string // base64-encoded 32-byte key, required

	DriveRootFolder string // Drive root folder name

	// Yandex OAuth: both empty turns Yandex Disk off, see YandexEnabled.
	YandexClientID     string
	YandexClientSecret string

	// FeedbackChatID is the chat that receives user feedback and where replies are
	// written: a private chat or a group. Zero disables feedback.
	FeedbackChatID int64

	CustomEmoji bool // custom emoji in texts and on buttons; false shows ordinary emoji instead
}

// Load reads settings from env, applies defaults and validates them.
func Load() (Config, error) {
	env := getenv("APP_ENV", "dev")
	publicURL := os.Getenv("PUBLIC_URL")
	if publicURL == "" && env == "dev" {
		publicURL = devPublicURL
	}

	feedbackChatID, err := optionalInt("FEEDBACK_CHAT_ID", os.Getenv("FEEDBACK_CHAT_ID"))
	if err != nil {
		return Config{}, err
	}

	slots, err := mediaSlots(getenv("MEDIA_SLOTS", "1"))
	if err != nil {
		return Config{}, err
	}
	guard, err := intakeGuard(getenv("INTAKE_GUARD", intakeGuardOff))
	if err != nil {
		return Config{}, err
	}
	role := getenv("PROCESS_ROLE", RoleAll)
	// A worker never applies migrations, so its default is off; an explicit true
	// is still refused by validateRole.
	migrateDefault := "true"
	if role == RoleWorker {
		migrateDefault = "false"
	}
	migrateOnStart, err := optionalBool("MIGRATE_ON_START", getenv("MIGRATE_ON_START", migrateDefault))
	if err != nil {
		return Config{}, err
	}
	customEmoji, err := optionalBool("CUSTOM_EMOJI", getenv("CUSTOM_EMOJI", "true"))
	if err != nil {
		return Config{}, err
	}
	cloudWorkers, err := cloudCapacity("CLOUD_WORKERS", getenv("CLOUD_WORKERS", "1"))
	if err != nil {
		return Config{}, err
	}
	perOwner, err := cloudCapacity("CLOUD_WORKERS_PER_OWNER", getenv("CLOUD_WORKERS_PER_OWNER", "1"))
	if err != nil {
		return Config{}, err
	}
	toolsBot, err := otherBot("TOOLS_BOT_USERNAME", os.Getenv("TOOLS_BOT_USERNAME"))
	if err != nil {
		return Config{}, err
	}
	cfg := Config{
		MediaSlots:     slots,
		MigrateOnStart: migrateOnStart,
		IntakeGuard:    guard,
		ProcessRole:    role,
		Env:            env,
		LogLevel:       getenv("LOG_LEVEL", defaultLogLevel),
		HTTPAddr:       ":" + getenv("PORT", defaultPort),
		DatabaseURL:    getenv("DATABASE_URL", defaultDatabaseURL),

		CloudWorkers:         cloudWorkers,
		CloudWorkersPerOwner: perOwner,

		DriveRootFolder: getenv("DRIVE_ROOT_FOLDER", gdrive.DefaultRootFolder),

		TelegramToken:         os.Getenv("TELEGRAM_TOKEN"),
		TelegramMode:          getenv("TELEGRAM_MODE", defaultTelegramMode),
		TelegramWebhookSecret: os.Getenv("TELEGRAM_WEBHOOK_SECRET"),
		TelegramBotUsername:   os.Getenv("TELEGRAM_BOT_USERNAME"),

		ToolsBotUsername: toolsBot,

		PublicURL: publicURL,

		GoogleClientID:     os.Getenv("GOOGLE_CLIENT_ID"),
		GoogleClientSecret: os.Getenv("GOOGLE_CLIENT_SECRET"),
		TokenEncKey:        os.Getenv("TOKEN_ENC_KEY"),

		YandexClientID:     os.Getenv("YANDEX_CLIENT_ID"),
		YandexClientSecret: os.Getenv("YANDEX_CLIENT_SECRET"),

		FeedbackChatID: feedbackChatID,
		CustomEmoji:    customEmoji,
	}

	if err := cfg.validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c Config) validate() error {
	if err := (common{
		env: c.Env, logLevel: c.LogLevel, databaseURL: c.DatabaseURL, token: c.TelegramToken,
		mode: c.TelegramMode, webhookSecret: c.TelegramWebhookSecret,
	}).validate(); err != nil {
		return err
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
	if err := c.CheckToolsBot(); err != nil {
		return err
	}

	return c.validateRole()
}

// CheckToolsBot refuses a Most Tools that is this very bot. Load calls it; call it
// again once getMe has filled in an empty TelegramBotUsername.
func (c Config) CheckToolsBot() error {
	return notItself("TOOLS_BOT_USERNAME", c.ToolsBotUsername, c.TelegramBotUsername)
}

// validateRole checks the process role and the cloud capacity against each other.
func (c Config) validateRole() error {
	switch c.ProcessRole {
	case RoleAll:
	case RoleWorker:
		// Schema changes belong to the pre-deploy command or the intake process;
		// a worker only verifies the schema, so a scaled-out fleet never races DDL.
		if c.MigrateOnStart {
			return fmt.Errorf("MIGRATE_ON_START: must be false when PROCESS_ROLE=worker")
		}
	default:
		return fmt.Errorf("PROCESS_ROLE: unknown value %q", c.ProcessRole)
	}
	if c.CloudWorkersPerOwner > c.CloudWorkers {
		return fmt.Errorf("CLOUD_WORKERS_PER_OWNER: must not exceed CLOUD_WORKERS")
	}
	return nil
}

// common are the settings of every bot that keeps its data in a database.
type common struct {
	env, logLevel, databaseURL, token, mode, webhookSecret string
}

func (c common) validate() error {
	if err := (Migration{DatabaseURL: c.databaseURL, LogLevel: c.logLevel}).validate(c.env); err != nil {
		return err
	}
	return telegram{token: c.token, mode: c.mode, webhookSecret: c.webhookSecret}.validate()
}

// telegram are the Telegram settings every bot of the series has.
type telegram struct {
	token, mode, webhookSecret string
}

func (t telegram) validate() error {
	if t.token == "" {
		return fmt.Errorf("TELEGRAM_TOKEN: must not be empty")
	}

	switch t.mode {
	case "polling":
	case "webhook":
		if t.webhookSecret == "" {
			return fmt.Errorf("TELEGRAM_WEBHOOK_SECRET: required when TELEGRAM_MODE=webhook")
		}
	default:
		return fmt.Errorf("TELEGRAM_MODE: unknown value %q", t.mode)
	}
	return nil
}

// validateProcess checks what any process of the series reads, with a database
// or without: the environment and the log level.
func validateProcess(env, logLevel string) error {
	switch env {
	case "dev", "prod":
	default:
		return fmt.Errorf("APP_ENV: unknown value %q", env)
	}

	switch logLevel {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("LOG_LEVEL: unknown value %q", logLevel)
	}
	return nil
}

// Defaults shared by every bot's config; devPublicURL is the base URL of a local run.
const (
	defaultLogLevel     = "info"
	defaultPort         = "8080"
	defaultDatabaseURL  = "postgres://most:most@localhost:5432/most?sslmode=disable"
	defaultTelegramMode = "polling"
	devPublicURL        = "http://localhost:" + defaultPort
)

// YandexEnabled reports whether Yandex Disk is configured; without it the bot
// offers Google Drive only.
func (c Config) YandexEnabled() bool { return c.YandexClientID != "" }

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// optionalInt reads a whole number; empty is zero.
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

// optionalBool reads a switch; empty is false.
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

// INTAKE_GUARD values: off keeps every replica taking updates, the behavior
// before the guard existed, so the guard is switched on per environment.
const (
	intakeGuardOff      = "off"
	intakeGuardAdvisory = "advisory"
)

// intakeGuard reports whether INTAKE_GUARD asks for the advisory intake lock.
func intakeGuard(raw string) (bool, error) {
	switch raw {
	case intakeGuardOff:
		return false, nil
	case intakeGuardAdvisory:
		return true, nil
	default:
		return false, fmt.Errorf("INTAKE_GUARD: unknown value %q", raw)
	}
}

// PROCESS_ROLE values: all takes Telegram updates, serves the web pages and
// works the queue in one process; worker only works the queue, next to an
// intake process of the same bot and environment.
const (
	RoleAll    = "all"
	RoleWorker = "worker"
)

// maxCloudWorkers bounds CLOUD_WORKERS (and so CLOUD_WORKERS_PER_OWNER) per
// process. Every running cloud job holds one dedicated cloud-lock session
// outside the pgx pool (postgres.CloudLocks caps those at 16 per process, shared
// with user actions and notices), so 4 jobs leave most of them to interactive
// work; the job's short reads and River's own fetches use the pool, which pgx
// sizes to max(4, CPUs). File bytes stay bounded by MEDIA_SLOTS, not by this:
// an upload downloads only inside a media admission slot, and a job that gets
// none is snoozed. Provider rate limits are per user and per app; one job per
// owner (CLOUD_WORKERS_PER_OWNER) keeps each user's request rate where it is
// today. Raise it only with the measurements in docs/operations.md.
const maxCloudWorkers = 4

// cloudCapacity reads a cloud worker count in 1..maxCloudWorkers.
func cloudCapacity(key, raw string) (int, error) {
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > maxCloudWorkers {
		return 0, fmt.Errorf("%s: must be 1..%d", key, maxCloudWorkers)
	}
	return n, nil
}

// mediaSlots permits only the conservative capacity and the measured candidate.
func mediaSlots(raw string) (int, error) {
	n, err := strconv.Atoi(raw)
	if err != nil || n < admission.DefaultSlots || n > admission.MaxSlots {
		return 0, fmt.Errorf("MEDIA_SLOTS: must be %d..%d", admission.DefaultSlots, admission.MaxSlots)
	}
	return n, nil
}
