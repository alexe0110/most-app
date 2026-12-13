//go:build integration

package postgres_test

import (
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/alexe0110/most-app/internal/platform/db/dbtest"
)

// TestMain shares one Postgres container across the package's tests.
func TestMain(m *testing.M) { os.Exit(dbtest.Run(m)) }

func newPool(t *testing.T) *pgxpool.Pool { return dbtest.New(t) }
