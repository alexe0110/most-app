package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Connect opens a pgx connection pool and verifies it with a ping.
func Connect(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		// An invalid connection string cannot reliably be redacted by pgx.
		return nil, errors.New("invalid PostgreSQL configuration (DATABASE_URL)")
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping Postgres: %w", safeDatabaseError(err))
	}
	return pool, nil
}

// safeDatabaseError keeps actionable error classes without exposing connection
// settings, SQL statements or server error details that may contain user data.
func safeDatabaseError(err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	}
	var serverErr *pgconn.PgError
	if errors.As(err, &serverErr) {
		return fmt.Errorf("PostgreSQL SQLSTATE %s", serverErr.Code)
	}
	return errors.New("database operation failed")
}
