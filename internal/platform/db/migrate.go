package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

// Schema describes one service's migration history. River belongs only to
// services that own its queue.
type Schema struct {
	FS    fs.FS
	Table string
	River bool
}

const (
	// Distinct from goose's default lock. All new migration entry points take
	// this lock before goose's, holding it until River has finished.
	migrationLockID  int64 = 0x4d4f53544d494752
	migrationTimeout       = 10 * time.Minute
)

// Prepare either applies the schema's migrations or verifies its recorded
// versions without issuing DDL. A missing required version prevents startup.
func (s Schema) Prepare(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger, apply bool) error {
	ctx, cancel := context.WithTimeout(ctx, migrationTimeout)
	defer cancel()
	// Independent SQL sessions keep the outer and goose locks from being
	// returned to the runtime's pgx pool, even if migration is cancelled.
	sqlDB := sql.OpenDB(stdlib.GetConnector(*pool.Config().ConnConfig))
	defer func() { _ = sqlDB.Close() }() // best effort; closing releases session locks

	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return fmt.Errorf("goose locker: %w", err)
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, s.FS,
		goose.WithTableName(s.Table), goose.WithSessionLocker(locker))
	if err != nil {
		return fmt.Errorf("goose provider: %w", err)
	}
	if apply {
		conn, err := lockMigration(ctx, sqlDB)
		if err != nil {
			return err
		}
		// Returning the connection followed by closing sqlDB releases the
		// session lock even on a cancelled context. Keep it through verification.
		defer func() { _ = conn.Close() }() // sqlDB closes the physical connection
		if err := applyGoose(ctx, provider, log.With("version_table", s.Table)); err != nil {
			return err
		}
		if s.River {
			if err := migrateRiver(ctx, pool, log); err != nil {
				return err
			}
		}
	}
	if err := checkGoose(ctx, sqlDB, provider, s.Table, log); err != nil {
		return err
	}
	if s.River {
		return checkRiver(ctx, pool, log)
	}
	return nil
}

func applyGoose(ctx context.Context, provider *goose.Provider, log *slog.Logger) error {
	results, err := provider.Up(ctx)
	var partial *goose.PartialError
	if errors.As(err, &partial) {
		results = partial.Applied
	}
	// Goose's verbose mode also logs every SQL statement. Report committed
	// versions directly, including those preceding a failed migration.
	for _, result := range results {
		log.InfoContext(ctx, "goose migration applied", "version", result.Source.Version)
	}
	if partial != nil {
		return fmt.Errorf("goose up: migration version %d: %w", partial.Failed.Source.Version, safeDatabaseError(err))
	}
	if err != nil {
		return fmt.Errorf("goose up: %w", safeDatabaseError(err))
	}
	return nil
}

func lockMigration(ctx context.Context, sqlDB *sql.DB) (*sql.Conn, error) {
	locker, err := lock.NewPostgresSessionLocker(lock.WithLockID(migrationLockID))
	if err != nil {
		return nil, fmt.Errorf("migration locker: %w", err)
	}
	conn, err := sqlDB.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("migration lock connection: %w", safeDatabaseError(err))
	}
	if err := locker.SessionLock(ctx, conn); err != nil {
		_ = conn.Close() // caller closes sqlDB and releases any acquired lock
		return nil, fmt.Errorf("migration lock: %w", safeDatabaseError(err))
	}
	return conn, nil
}
