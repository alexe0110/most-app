package db

import (
	"context"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
)

func TestConnect_invalidConfigurationHidesCredentials(t *testing.T) {
	for _, dsn := range []string{
		"postgres://user:secret-marker@localhost/db?port=invalid",
		"postgres://user:secret-marker@localhost/db?pool_max_conns=invalid",
		"password='secret-marker",
	} {
		pool, err := Connect(t.Context(), dsn)
		require.Nil(t, pool)
		require.EqualError(t, err, "invalid PostgreSQL configuration (DATABASE_URL)")
	}
}

func TestSafeDatabaseError(t *testing.T) {
	serverErr := &pgconn.PgError{Code: "23505", Message: "secret-marker", Detail: "secret-marker"}
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"server details", fmt.Errorf("secret-marker: %w", serverErr), "PostgreSQL SQLSTATE 23505"},
		{"unknown error", fmt.Errorf("secret-marker"), "database operation failed"},
		{"cancelled", fmt.Errorf("secret-marker: %w", context.Canceled), context.Canceled.Error()},
		{"deadline", fmt.Errorf("secret-marker: %w", context.DeadlineExceeded), context.DeadlineExceeded.Error()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.EqualError(t, safeDatabaseError(tt.err), tt.want)
		})
	}
}
