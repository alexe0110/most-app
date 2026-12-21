package config

import (
	"fmt"
	"os"
)

// MigrationMode accepts the binary's fixed migration command and verifies its
// service identity when BOT is configured, before any database access.
func MigrationMode(args []string, bot string) (bool, error) {
	if configured := os.Getenv("BOT"); configured != "" && configured != bot {
		return false, fmt.Errorf("BOT does not match %s binary", bot)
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
	switch env {
	case "dev", "prod":
	default:
		return fmt.Errorf("APP_ENV: unknown value %q", env)
	}

	switch c.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("LOG_LEVEL: unknown value %q", c.LogLevel)
	}

	if c.DatabaseURL == "" {
		return fmt.Errorf("DATABASE_URL: must not be empty")
	}

	return nil
}
