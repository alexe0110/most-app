//go:build integration

package migrations_test

import (
	"bytes"
	"context"
	"log/slog"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3/lock"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/db/dbtest"
	"github.com/alexe0110/most-app/migrations"
)

func relationExists(t *testing.T, pool *pgxpool.Pool, name string) bool {
	t.Helper()
	var exists bool
	require.NoError(t, pool.QueryRow(t.Context(), "select to_regclass($1) is not null", name).Scan(&exists))
	return exists
}

func TestMigrationStartup_ownedSchemas(t *testing.T) {
	tests := []struct {
		name      string
		owner     migrations.Set
		other     migrations.Set
		relation  string
		unrelated string
	}{
		{"files", migrations.Docsbot(), migrations.Stickerbot(), "documents", "stickers.users"},
		{"stickers", migrations.Stickerbot(), migrations.Docsbot(), "stickers.users", "documents"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := dbtest.NewEmpty(t)
			log := slog.Default()
			require.Error(t, tt.owner.Prepare(t.Context(), pool, log, false))
			require.False(t, relationExists(t, pool, tt.owner.Table))
			require.False(t, relationExists(t, pool, "river_migration"))

			require.NoError(t, tt.owner.Prepare(t.Context(), pool, log, true))
			require.True(t, relationExists(t, pool, tt.owner.Table))
			require.True(t, relationExists(t, pool, tt.relation))
			require.Equal(t, tt.owner.River, relationExists(t, pool, "river_migration"))
			require.False(t, relationExists(t, pool, tt.other.Table))
			require.False(t, relationExists(t, pool, tt.unrelated))

			require.Error(t, tt.other.Prepare(t.Context(), pool, log, false))
			require.False(t, relationExists(t, pool, tt.other.Table))
			require.NoError(t, tt.owner.Prepare(t.Context(), pool, log, true))
			require.NoError(t, tt.owner.Prepare(t.Context(), pool, log, false))
		})
	}
}

func TestMigrationStartup_readOnly(t *testing.T) {
	pool := dbtest.New(t)
	cfg := pool.Config()
	cfg.ConnConfig.RuntimeParams["default_transaction_read_only"] = "on"
	readOnly, err := pgxpool.NewWithConfig(t.Context(), cfg)
	require.NoError(t, err)
	defer readOnly.Close()
	for _, set := range migrations.All() {
		require.NoError(t, set.Prepare(t.Context(), readOnly, slog.Default(), false))
	}

	// A missing required River version is rejected even though all goose
	// versions are present, without repairing the history at runtime.
	_, err = pool.Exec(t.Context(), "delete from river_migration where line = 'main' and version = (select max(version) from river_migration where line = 'main')")
	require.NoError(t, err)
	require.ErrorContains(t, migrations.Docsbot().Prepare(t.Context(), readOnly, slog.Default(), false), "river schema check")
	require.NoError(t, migrations.Stickerbot().Prepare(t.Context(), readOnly, slog.Default(), false))
}

func TestMigrationStartup_concurrent(t *testing.T) {
	pool := dbtest.NewEmpty(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	var wg sync.WaitGroup
	results := make(chan error, 3)
	start := make(chan struct{})
	for _, set := range []migrations.Set{migrations.Docsbot(), migrations.Docsbot(), migrations.Stickerbot()} {
		wg.Go(func() {
			<-start
			results <- set.Prepare(ctx, pool, slog.Default(), true)
		})
	}
	close(start)
	wg.Wait()
	close(results)
	for err := range results {
		require.NoError(t, err)
	}
	for _, set := range migrations.All() {
		require.NoError(t, set.Prepare(ctx, pool, slog.Default(), false))
	}
}

func TestMigrationStartup_failureAndRetry(t *testing.T) {
	pool := dbtest.NewEmpty(t)
	set := migrations.Docsbot()
	// Goose commits before River, which must fail at the conflicting table.
	_, err := pool.Exec(t.Context(), "create table river_job (id int)")
	require.NoError(t, err)
	require.ErrorContains(t, set.Prepare(t.Context(), pool, slog.Default(), true), "river migrate up")
	require.True(t, relationExists(t, pool, set.Table))
	require.ErrorContains(t, set.Prepare(t.Context(), pool, slog.Default(), false), "river schema check")
	_, err = pool.Exec(t.Context(), "drop table river_job")
	require.NoError(t, err)
	require.NoError(t, set.Prepare(t.Context(), pool, slog.Default(), true))
	require.NoError(t, set.Prepare(t.Context(), pool, slog.Default(), false))
}

func TestMigrationStartup_failedGoose(t *testing.T) {
	pool := dbtest.NewEmpty(t)
	fsys := fstest.MapFS{
		"0001_test.sql": {Data: []byte("-- +goose Up\ncreate table before_failure (id int);")},
		"0002_test.sql": {Data: []byte("-- +goose Up\nselect 'synthetic-marker'::int;")},
	}
	set := migrations.Set{FS: fsys, Table: "test_versions", River: true}
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	err := set.Prepare(t.Context(), pool, log, true)
	require.ErrorContains(t, err, "goose up: migration version 2")
	require.NotContains(t, err.Error(), "synthetic-marker")
	require.Contains(t, logs.String(), `"msg":"goose migration applied","version_table":"test_versions","version":1`)
	require.NotContains(t, logs.String(), "synthetic-marker")
	require.True(t, relationExists(t, pool, "before_failure"))
	require.False(t, relationExists(t, pool, "river_migration"))
	require.ErrorContains(t, set.Prepare(t.Context(), pool, slog.Default(), false), "version 2")

	fsys["0002_test.sql"] = &fstest.MapFile{Data: []byte("-- +goose Up\ncreate table after_failure (id int);")}
	logs.Reset()
	require.NoError(t, set.Prepare(t.Context(), pool, log, true))
	require.Contains(t, logs.String(), `"msg":"goose migration applied","version_table":"test_versions","version":2`)
	require.NotContains(t, logs.String(), `"msg":"goose migration applied","version_table":"test_versions","version":1`)
	require.NoError(t, set.Prepare(t.Context(), pool, slog.Default(), false))
}

func TestMigrationStartup_cancelledLock(t *testing.T) {
	pool := dbtest.NewEmpty(t)
	sqlDB := stdlib.OpenDBFromPool(pool)
	defer func() { require.NoError(t, sqlDB.Close()) }()
	conn, err := sqlDB.Conn(t.Context())
	require.NoError(t, err)
	defer func() { require.NoError(t, conn.Close()) }()
	locker, err := lock.NewPostgresSessionLocker()
	require.NoError(t, err)
	require.NoError(t, locker.SessionLock(t.Context(), conn))

	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	set := migrations.Docsbot()
	require.Error(t, set.Prepare(ctx, pool, slog.Default(), true))
	require.NoError(t, locker.SessionUnlock(t.Context(), conn))
	require.NoError(t, set.Prepare(t.Context(), pool, slog.Default(), true))
}

func TestMigrationStartup_compatibleNewerHistory(t *testing.T) {
	pool := dbtest.New(t)
	set := migrations.Docsbot()
	_, err := pool.Exec(t.Context(), "insert into goose_db_version (version_id, is_applied) values (999, true)")
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), "insert into river_migration (line, version) values ('main', 999)")
	require.NoError(t, err)
	require.NoError(t, set.Prepare(t.Context(), pool, slog.Default(), false))
	require.NoError(t, set.Prepare(t.Context(), pool, slog.Default(), true))

	// A newer recorded version cannot substitute for a missing required one.
	_, err = pool.Exec(t.Context(), "delete from goose_db_version where version_id = 1")
	require.NoError(t, err)
	require.ErrorContains(t, set.Prepare(t.Context(), pool, slog.Default(), false), "version 1")
}

func TestMigrationStartup_lockCoversRiver(t *testing.T) {
	for _, cancelMigration := range []bool{false, true} {
		name := "completes"
		if cancelMigration {
			name = "cancelled"
		}
		t.Run(name, func(t *testing.T) {
			pool := dbtest.New(t)
			tx, err := pool.Begin(t.Context())
			require.NoError(t, err)
			defer func() { _ = tx.Rollback(context.Background()) }() // rollback after test failure
			_, err = tx.Exec(t.Context(), "lock table river_migration in access exclusive mode")
			require.NoError(t, err)

			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			migrateCtx, stopMigration := context.WithCancel(ctx)
			defer stopMigration()
			result := make(chan error, 1)
			go func() { result <- migrations.Docsbot().Prepare(migrateCtx, pool, slog.Default(), true) }()
			require.Eventually(t, func() bool {
				var waiting bool
				err := pool.QueryRow(ctx, `select exists (select 1 from pg_stat_activity
					where datname = current_database() and wait_event_type = 'Lock'
					and query ilike '%river_migration%' and pid <> pg_backend_pid())`).Scan(&waiting)
				return err == nil && waiting
			}, 10*time.Second, 50*time.Millisecond)

			otherCtx, stop := context.WithTimeout(ctx, 300*time.Millisecond)
			defer stop()
			err = migrations.Stickerbot().Prepare(otherCtx, pool, slog.Default(), true)
			require.ErrorContains(t, err, "migration lock")
			if cancelMigration {
				stopMigration()
				require.ErrorContains(t, <-result, "river migrate up")
				// River is still blocked, so Stickers can proceed only if the
				// cancelled migration released the full sequence lock.
				require.NoError(t, migrations.Stickerbot().Prepare(ctx, pool, slog.Default(), true))
				require.NoError(t, tx.Commit(ctx))
				require.NoError(t, migrations.Docsbot().Prepare(ctx, pool, slog.Default(), true))
				return
			}
			require.NoError(t, tx.Commit(ctx))
			require.NoError(t, <-result)
			require.NoError(t, migrations.Stickerbot().Prepare(ctx, pool, slog.Default(), true))
		})
	}
}
