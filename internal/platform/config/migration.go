package config

import (
	"fmt"
	"os"
)

// MigrationMode accepts the binary's fixed migration command and verifies its
// service identity when BOT is configured, before any database access.
func MigrationMode(args []string, bot string) (bool, error) {
	if err := checkBot(bot); err != nil {
		return false, err
	}
	switch {
	case len(args) == 0:
		return false, nil
	case len(args) == 1 && args[0] == "migrate":
		return true, nil
	default:
		return false, fmt.Errorf("usage: %s [migrate]", bot)
	}
}

// RuntimeMode is MigrationMode of a bot without a database: its binary has no
// commands, so any argument is an error.
func RuntimeMode(args []string, bot string) error {
	if err := checkBot(bot); err != nil {
		return err
	}
	if len(args) > 0 {
		return fmt.Errorf("usage: %s (no arguments)", bot)
	}
	return nil
}

// checkBot refuses to run the binary of bot in the service of another one; an
// unset BOT, as in a local run, is fine.
func checkBot(bot string) error {
	if configured := os.Getenv("BOT"); configured != "" && configured != bot {
		return fmt.Errorf("BOT does not match %s binary", bot)
	}
	return nil
}

// Migration holds the database-only settings needed by the pre-deploy command.
type Migration struct {
	DatabaseURL string
	LogLevel    string
}

// LoadMigration reads and validates settings without requiring bot credentials.
func LoadMigration() (Migration, error) {
	env := getenv("APP_ENV", "dev")
	cfg := Migration{
		DatabaseURL: getenv("DATABASE_URL", defaultDatabaseURL),
		LogLevel:    getenv("LOG_LEVEL", defaultLogLevel),
	}
	if err := cfg.validate(env); err != nil {
		return Migration{}, err
	}
	return cfg, nil
}

func (c Migration) validate(env string) error {
	if err := validateProcess(env, c.LogLevel); err != nil {
		return err
	}
	if c.DatabaseURL == "" {
		return fmt.Errorf("DATABASE_URL: must not be empty")
	}
	return nil
}
