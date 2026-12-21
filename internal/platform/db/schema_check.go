package db

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/database"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
)

func checkGoose(ctx context.Context, sqlDB *sql.DB, provider *goose.Provider, table string, log *slog.Logger) error {
	// Provider.Status and GetDBVersion initialize the version table if absent.
	// Read the existing history directly through goose's store instead.
	store, err := database.NewStore(database.DialectPostgres, table)
	if err != nil {
		return fmt.Errorf("goose store: %w", err)
	}
	tx, err := sqlDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return fmt.Errorf("goose read-only check: %w", safeDatabaseError(err))
	}
	defer func() { _ = tx.Rollback() }() // read-only transaction, no writes to preserve
	history, err := store.ListMigrations(ctx, tx)
	if err != nil {
		return fmt.Errorf("read migration history %s: %w", table, safeDatabaseError(err))
	}
	// Old goose histories can contain several events per version. The store
	// returns latest first, so only the latest state for each version counts.
	applied := make(map[int64]bool, len(history))
	var current int64
	for _, entry := range history {
		if _, seen := applied[entry.Version]; !seen {
			applied[entry.Version] = entry.IsApplied
			if entry.IsApplied {
				current = max(current, entry.Version)
			}
		}
	}
	if !applied[0] {
		return fmt.Errorf("migration history %s is missing its initial version", table)
	}
	for _, source := range provider.ListSources() {
		if !applied[source.Version] {
			return fmt.Errorf("missing migration %s version %d; run migrate", table, source.Version)
		}
	}
	log.InfoContext(ctx, "goose schema ready", "version_table", table, "current_version", current)
	return nil
}

func migrateRiver(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger) error {
	migrator, err := rivermigrate.New(riverpgxv5.New(pool), &rivermigrate.Config{Logger: log})
	if err != nil {
		return fmt.Errorf("new river migrator: %w", err)
	}
	if _, err := migrator.Migrate(ctx, rivermigrate.DirectionUp, nil); err != nil {
		return fmt.Errorf("river migrate up: %w", safeDatabaseError(err))
	}
	return nil
}

func checkRiver(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger) error {
	migrator, err := rivermigrate.New(riverpgxv5.New(pool), &rivermigrate.Config{Logger: log})
	if err != nil {
		return fmt.Errorf("new river migrator: %w", err)
	}
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return fmt.Errorf("river read-only check: %w", safeDatabaseError(err))
	}
	defer func() {
		// Release the pooled connection even after cancellation.
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanupCtx) // read-only transaction; pgx discards the connection if rollback fails
	}()
	result, err := migrator.ValidateTx(ctx, tx, nil)
	if err != nil {
		return fmt.Errorf("river schema check: %w", safeDatabaseError(err))
	}
	if !result.OK {
		return fmt.Errorf("river schema check: %v; run migrate", result.Messages)
	}
	versions := migrator.AllVersions()
	log.InfoContext(ctx, "river schema ready", "required_version", versions[len(versions)-1].Version)
	return nil
}
