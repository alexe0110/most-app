package migrations

import (
	"context"

	"github.com/alexe0110/most-app/internal/platform/config"
	"github.com/alexe0110/most-app/internal/platform/db"
	"github.com/alexe0110/most-app/internal/platform/logging"
)

// Run applies a binary's own migrations without initializing its runtime.
func Run(ctx context.Context, set Set, revision string) error {
	cfg, err := config.LoadMigration()
	if err != nil {
		return err
	}
	log := logging.New(cfg.LogLevel)
	log.InfoContext(ctx, "migration starting", "revision", revision, "version_table", set.Table)
	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	return set.Prepare(ctx, pool, log, true)
}
