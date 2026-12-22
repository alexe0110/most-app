//go:build integration

package migrations_test

import (
	"fmt"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/db/dbtest"
	"github.com/alexe0110/most-app/migrations"
)

// The storage provider migrations: 0015 documents.remote_id/backup_provider,
// 0016 drive_folders.provider, 0017 oauth_states.provider, 0018
// docs_settings.storage_provider.
const (
	storageFirst int64 = 15
	storageLast  int64 = 18
)

// TestMain shares one Postgres container across the package's tests.
func TestMain(m *testing.M) { os.Exit(dbtest.Run(m)) }

// newProvider returns a goose provider of the Most Files set over a fresh, fully
// migrated database. The tests roll back with DownTo(storageFirst-1), which also
// rolls back every later migration: an irreversible 0019+ would need these tests
// adjusted.
func newProvider(t *testing.T) (*pgxpool.Pool, *goose.Provider) {
	t.Helper()
	pool := dbtest.New(t)
	return pool, setProvider(t, pool, migrations.Docsbot())
}

// setProvider returns a goose provider of one bot's set, recording versions in
// the set's own table.
func setProvider(t *testing.T, pool *pgxpool.Pool, set migrations.Set) *goose.Provider {
	t.Helper()
	sqlDB := stdlib.OpenDBFromPool(pool)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, set.FS, goose.WithTableName(set.Table))
	require.NoError(t, err)
	return provider
}

// lastVersion is the newest migration of the provider's set.
func lastVersion(t *testing.T, provider *goose.Provider) int64 {
	t.Helper()
	sources := provider.ListSources()
	require.NotEmpty(t, sources)
	return sources[len(sources)-1].Version
}

// Both sets on one database keep apart: each table records only its own set, so
// one bot's deploy never sees or applies the other's migrations.
func TestSets_recordVersionsInOwnTables(t *testing.T) {
	pool := dbtest.New(t)
	tests := []struct {
		name string
		set  migrations.Set
	}{
		{"most files", migrations.Docsbot()},
		{"most stickers", migrations.Stickerbot()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			provider := setProvider(t, pool, tt.set)
			got, err := provider.GetDBVersion(t.Context())
			require.NoError(t, err)
			require.Equal(t, lastVersion(t, provider), got)

			var applied int
			require.NoError(t, pool.QueryRow(t.Context(),
				`select count(*) from `+tt.set.Table+` where version_id > 0`).Scan(&applied))
			require.Len(t, provider.ListSources(), applied)
		})
	}
}

// The Most Stickers set rolls back to nothing and applies again, without
// touching the Most Files schema.
func TestStickerbotSet_downToZeroAndUpAgain(t *testing.T) {
	pool := dbtest.New(t)
	provider := setProvider(t, pool, migrations.Stickerbot())
	docsbot := setProvider(t, pool, migrations.Docsbot())
	ctx := t.Context()
	docsVersion := lastVersion(t, docsbot)

	steps := []struct {
		name        string
		run         func() error
		wantVersion int64
		wantSchema  bool
	}{
		{"down to zero", func() error { _, err := provider.DownTo(ctx, 0); return err }, 0, false},
		{"up again", func() error { _, err := provider.Up(ctx); return err }, lastVersion(t, provider), true},
	}
	for _, step := range steps {
		require.NoError(t, step.run(), step.name)

		got, err := provider.GetDBVersion(ctx)
		require.NoError(t, err, step.name)
		require.Equal(t, step.wantVersion, got, step.name)
		var exists bool
		require.NoError(t, pool.QueryRow(ctx, `select to_regnamespace('stickers') is not null`).Scan(&exists))
		require.Equal(t, step.wantSchema, exists, step.name)

		docs, err := docsbot.GetDBVersion(ctx)
		require.NoError(t, err, step.name)
		require.Equal(t, docsVersion, docs, step.name)
	}
}

// exec runs fixture SQL.
func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	_, err := pool.Exec(t.Context(), sql, args...)
	require.NoError(t, err)
}

// Data written by the old schema reads as Google after the upgrade: every file,
// folder and state so far was Google's, and connected users chose Google.
func TestStorageMigrations_upKeepsOldDataAsGoogle(t *testing.T) {
	pool, provider := newProvider(t)
	ctx := t.Context()
	_, err := provider.DownTo(ctx, storageFirst-1)
	require.NoError(t, err)

	user := func(tgID int64) string {
		t.Helper()
		var id string
		require.NoError(t, pool.QueryRow(ctx, `insert into users (tg_user_id) values ($1) returning id::text`, tgID).Scan(&id))
		return id
	}
	doc := func(user, unique, backup, driveFileID string) string {
		t.Helper()
		var id string
		require.NoError(t, pool.QueryRow(ctx,
			`insert into documents (user_id, status, kind, category, title, tg_file_id, tg_file_unique_id, backup_status, drive_file_id)
			 values ($1::uuid, 'saved', 'document', 'other', 't', $2, $2, $3, nullif($4, '')) returning id::text`,
			user, unique, backup, driveFileID).Scan(&id))
		return id
	}
	integration := func(user, status string) {
		t.Helper()
		exec(t, pool, `insert into integrations (user_id, bot, provider, status) values ($1::uuid, 'docs', 'google', $2)`, user, status)
	}

	active, revoked, disconnected, withSettings, none := user(1), user(2), user(3), user(4), user(5)
	backedUp := doc(active, "b", "backed_up", "g-1")
	failed := doc(active, "f", "failed", "")
	exec(t, pool, `insert into drive_folders (user_id, category, drive_folder_id) values ($1::uuid, 'passport', 'folder-1')`, active)
	exec(t, pool, `insert into oauth_states (state, user_id, bot, verifier, expires_at) values ('s-1', $1::uuid, 'docs', 'v', now() + interval '10 minutes')`, active)
	integration(active, "active")
	integration(revoked, "revoked")
	integration(disconnected, "disconnected")
	integration(withSettings, "active")
	exec(t, pool, `insert into docs_settings (user_id, inline_enabled) values ($1::uuid, false)`, withSettings)

	_, err = provider.UpTo(ctx, storageLast)
	require.NoError(t, err)

	// remote_id and backup_provider are set together or not at all.
	for _, cols := range []string{
		`'remote-x', null`,
		`null, 'google'`,
	} {
		_, err = pool.Exec(ctx,
			`insert into documents (user_id, status, kind, category, title, tg_file_id, tg_file_unique_id, backup_status, remote_id, backup_provider)
			 values ($1::uuid, 'saved', 'document', 'other', 't', 'x', 'x', 'backed_up', `+cols+`)`, active)
		var pgErr *pgconn.PgError
		require.ErrorAs(t, err, &pgErr, cols)
		require.Equal(t, "documents_remote_provider_check", pgErr.ConstraintName, cols)
	}

	docs := []struct {
		name         string
		id           string
		wantRemote   *string
		wantProvider *string
	}{
		{"backed up keeps its file, now Google's", backedUp, new("g-1"), new("google")},
		{"never uploaded has no cloud", failed, nil, nil},
	}
	for _, tt := range docs {
		t.Run(tt.name, func(t *testing.T) {
			var remote, prov *string
			require.NoError(t, pool.QueryRow(ctx, `select remote_id, backup_provider from documents where id = $1::uuid`, tt.id).Scan(&remote, &prov))
			require.Equal(t, tt.wantRemote, remote)
			require.Equal(t, tt.wantProvider, prov)
		})
	}

	var folderProvider, stateProvider string
	require.NoError(t, pool.QueryRow(ctx, `select provider from drive_folders where user_id = $1::uuid`, active).Scan(&folderProvider))
	require.Equal(t, "google", folderProvider)
	require.NoError(t, pool.QueryRow(ctx, `select provider from oauth_states where state = 's-1'`).Scan(&stateProvider))
	require.Equal(t, "google", stateProvider)

	settings := []struct {
		name        string
		user        string
		wantRow     bool
		wantStorage *string
		wantInline  bool
	}{
		{"active chose google", active, true, new("google"), true},
		{"revoked still chose google", revoked, true, new("google"), true},
		{"disconnected chose nothing", disconnected, false, nil, true},
		{"existing settings are kept", withSettings, true, new("google"), false},
		{"never connected chose nothing", none, false, nil, true},
	}
	for _, tt := range settings {
		t.Run(tt.name, func(t *testing.T) {
			var n int
			require.NoError(t, pool.QueryRow(ctx, `select count(*) from docs_settings where user_id = $1::uuid`, tt.user).Scan(&n))
			require.Equal(t, tt.wantRow, n == 1)
			if !tt.wantRow {
				return
			}
			var storage *string
			var inline bool
			require.NoError(t, pool.QueryRow(ctx,
				`select storage_provider, inline_enabled from docs_settings where user_id = $1::uuid`, tt.user).Scan(&storage, &inline))
			require.Equal(t, tt.wantStorage, storage)
			require.Equal(t, tt.wantInline, inline)
		})
	}
}

// Rolling back must not turn a Yandex file into a "Drive" one: the down refuses
// while one exists and, once it is gone, restores drive_file_id with its value.
func TestStorageMigrations_downRefusesYandexFiles(t *testing.T) {
	pool, provider := newProvider(t)
	ctx := t.Context()
	var user string
	require.NoError(t, pool.QueryRow(ctx, `insert into users (tg_user_id) values (1) returning id::text`).Scan(&user))
	insert := func(unique, cloud string) {
		t.Helper()
		exec(t, pool,
			`insert into documents (user_id, status, kind, category, title, tg_file_id, tg_file_unique_id, backup_status, remote_id, backup_provider)
			 values ($1::uuid, 'saved', 'document', 'other', 't', $2, $2, 'backed_up', $3, $4)`,
			user, unique, "remote-"+unique, cloud)
	}
	insert("g", "google")
	insert("y", "yandex")

	_, err := provider.DownTo(ctx, storageFirst-1)
	require.ErrorContains(t, err, "yandex")

	exec(t, pool, `delete from documents where backup_provider = 'yandex'`)
	_, err = provider.DownTo(ctx, storageFirst-1)
	require.NoError(t, err)

	var drive string
	require.NoError(t, pool.QueryRow(ctx, `select drive_file_id from documents where tg_file_unique_id = 'g'`).Scan(&drive))
	require.Equal(t, "remote-g", drive)
}

// The old key holds one folder per category, so the down keeps the Google folder
// and drops the rest; the whole range then applies again from the old schema.
func TestStorageMigrations_downKeepsGoogleFoldersAndUpReapplies(t *testing.T) {
	pool, provider := newProvider(t)
	ctx := t.Context()
	var user string
	require.NoError(t, pool.QueryRow(ctx, `insert into users (tg_user_id) values (1) returning id::text`).Scan(&user))
	exec(t, pool, `insert into drive_folders (user_id, provider, category, drive_folder_id) values ($1::uuid, 'google', 'passport', 'g-folder')`, user)
	exec(t, pool, `insert into drive_folders (user_id, provider, category, drive_folder_id) values ($1::uuid, 'yandex', 'passport', 'disk:/Most/passport')`, user)
	exec(t, pool, `insert into drive_folders (user_id, provider, category, drive_folder_id) values ($1::uuid, 'yandex', 'other', 'disk:/Most/other')`, user)

	_, err := provider.DownTo(ctx, storageFirst-1)
	require.NoError(t, err)

	var folder string
	var n int
	require.NoError(t, pool.QueryRow(ctx, `select count(*), min(drive_folder_id) from drive_folders`).Scan(&n, &folder))
	require.Equal(t, 1, n)
	require.Equal(t, "g-folder", folder)
	_, err = pool.Exec(ctx, `insert into drive_folders (user_id, category, drive_folder_id) values ($1::uuid, 'passport', 'dup')`, user)
	require.Error(t, err, "the old key allows one folder per category")

	_, err = provider.UpTo(ctx, storageLast)
	require.NoError(t, err)
	var cloud string
	require.NoError(t, pool.QueryRow(ctx, `select provider from drive_folders where user_id = $1::uuid`, user).Scan(&cloud))
	require.Equal(t, "google", cloud)
	exec(t, pool, `insert into drive_folders (user_id, provider, category, drive_folder_id) values ($1::uuid, 'yandex', 'passport', 'p')`, user)
}

// accounts is 0019: the provider account of connections, copies and folders.
const accounts int64 = 19

// Rows written before accounts were known stay unknown: no connection, copy or
// folder is claimed for an account, jobs queued by the old binary keep their
// arguments, and the old binary's writes still apply.
func TestAccountMigration_upLeavesAccountsUnknown(t *testing.T) {
	pool, provider := newProvider(t)
	ctx := t.Context()
	_, err := provider.DownTo(ctx, accounts-1)
	require.NoError(t, err)
	var user string
	require.NoError(t, pool.QueryRow(ctx, `insert into users (tg_user_id) values (1) returning id::text`).Scan(&user))
	exec(t, pool, `insert into integrations (user_id, bot, provider, refresh_token_enc, status) values ($1::uuid, 'docs', 'google', '\x01', 'active')`, user)
	exec(t, pool, `insert into integrations (user_id, bot, provider, refresh_token_enc, status) values ($1::uuid, 'docs', 'yandex', '\x02', 'disconnected')`, user)
	exec(t, pool, `insert into documents (user_id, status, kind, category, title, tg_file_id, tg_file_unique_id, backup_status, remote_id, backup_provider)
		values ($1::uuid, 'saved', 'document', 'other', 't', 'b', 'b', 'backed_up', 'remote-b', 'google'),
		       ($1::uuid, 'saved', 'document', 'other', 't', 'f', 'f', 'failed', null, null),
		       ($1::uuid, 'saved', 'document', 'other', 't', 'p', 'p', 'pending', null, null),
		       ($1::uuid, 'saved', 'document', 'other', 't', 'u', 'u', 'uploading', null, null)`, user)
	exec(t, pool, `insert into drive_folders (user_id, provider, category, drive_folder_id) values ($1::uuid, 'google', 'passport', 'folder-1')`, user)
	jobs := `select kind, args::text, state from river_job order by id`
	exec(t, pool, `insert into river_job (kind, args, queue, state) values
		('upload_document', jsonb_build_object('UserID', $1::text, 'DocumentID', 'd-1'), 'drive_upload', 'available'),
		('storage_sync', jsonb_build_object('UserID', $1::text, 'DocumentID', 'd-1'), 'drive_upload', 'retryable'),
		('storage_trash', jsonb_build_object('UserID', $1::text, 'RemoteID', 'remote-x', 'Provider', 'google'), 'drive_upload', 'available')`, user)
	before := queryRows(t, pool, jobs)

	_, err = provider.UpTo(ctx, accounts)
	require.NoError(t, err)

	var account *string
	var generation int64
	require.NoError(t, pool.QueryRow(ctx, `select account_key, generation from integrations where user_id = $1::uuid and provider = 'google'`, user).Scan(&account, &generation))
	require.Nil(t, account)
	require.Zero(t, generation)
	var token []byte
	require.NoError(t, pool.QueryRow(ctx, `select refresh_token_enc from integrations where user_id = $1::uuid and provider = 'yandex'`, user).Scan(&token))
	require.Empty(t, token)
	var pending int
	require.NoError(t, pool.QueryRow(ctx, `select count(*) from documents where tg_file_unique_id in ('p', 'u') and backup_status = 'none'`).Scan(&pending))
	require.Equal(t, 2, pending)
	var bound int
	require.NoError(t, pool.QueryRow(ctx,
		`select (select count(*) from documents where backup_account is not null) + (select count(*) from drive_folders where account_key is not null)`).Scan(&bound))
	require.Zero(t, bound, "no copy or folder is claimed for an account")
	require.Equal(t, before, queryRows(t, pool, jobs), "queued jobs keep their arguments")

	// An old binary clears remote_id alone, as its retry of a missing file does.
	exec(t, pool, `update documents set backup_account = 'k' where tg_file_unique_id = 'b'`)
	exec(t, pool, `update documents set remote_id = null, backup_provider = null where tg_file_unique_id = 'b'`)
}

// Rolling back would let old code treat one account's copies as another's: the
// down refuses while any binding exists and applies again once they are gone.
func TestAccountMigration_downRefusesBindings(t *testing.T) {
	bindings := []struct {
		name, set, clear string
	}{
		{"connection", `update integrations set account_key = 'k'`, `update integrations set account_key = null`},
		{"copy", `update documents set backup_account = 'k'`, `update documents set backup_account = null`},
		{"folder", `update drive_folders set account_key = 'k'`, `update drive_folders set account_key = null`},
	}
	for _, tt := range bindings {
		t.Run(tt.name, func(t *testing.T) {
			pool, provider := newProvider(t)
			ctx := t.Context()
			var user string
			require.NoError(t, pool.QueryRow(ctx, `insert into users (tg_user_id) values (1) returning id::text`).Scan(&user))
			exec(t, pool, `insert into integrations (user_id, bot, provider, status) values ($1::uuid, 'docs', 'google', 'active')`, user)
			exec(t, pool, `insert into documents (user_id, status, kind, category, title, tg_file_id, tg_file_unique_id, backup_status, remote_id, backup_provider)
				values ($1::uuid, 'saved', 'document', 'other', 't', 'b', 'b', 'backed_up', 'remote-b', 'google')`, user)
			exec(t, pool, `insert into drive_folders (user_id, provider, category, drive_folder_id) values ($1::uuid, 'google', 'passport', 'folder-1')`, user)
			exec(t, pool, tt.set)

			_, err := provider.DownTo(ctx, accounts-1)
			require.ErrorContains(t, err, "cloud account bindings exist")

			exec(t, pool, tt.clear)
			_, err = provider.DownTo(ctx, accounts-1)
			require.NoError(t, err)
			_, err = provider.UpTo(ctx, accounts)
			require.NoError(t, err)
		})
	}
}

// queryRows reads every row of a text-only query, in order.
func queryRows(t *testing.T, pool *pgxpool.Pool, sql string) [][]string {
	t.Helper()
	rows, err := pool.Query(t.Context(), sql)
	require.NoError(t, err)
	defer rows.Close()
	var out [][]string
	for rows.Next() {
		values, err := rows.Values()
		require.NoError(t, err)
		row := make([]string, len(values))
		for i, v := range values {
			row[i] = fmt.Sprint(v)
		}
		out = append(out, row)
	}
	require.NoError(t, rows.Err())
	return out
}

// inlineExplicit is 0020: a row with inline mode on for every live user that had
// none, as a missing row now reads as off.
const inlineExplicit int64 = 20

// Users keep the inline mode they had: one without a row had it on and gets a
// row saying so; an existing row, an opt-out above all, is untouched; a
// soft-deleted user gets nothing. Rolling back leaves the rows and applying
// again changes nothing.
func TestInlineExplicitMigration_keepsEffectiveSetting(t *testing.T) {
	pool, provider := newProvider(t)
	ctx := t.Context()
	_, err := provider.DownTo(ctx, inlineExplicit-1)
	require.NoError(t, err)
	user := func(tgID int64) string {
		t.Helper()
		var id string
		require.NoError(t, pool.QueryRow(ctx, `insert into users (tg_user_id) values ($1) returning id::text`, tgID).Scan(&id))
		return id
	}
	user(1) // no row
	optedOut, optedIn, cloudOnly, deleted := user(2), user(3), user(4), user(5)
	exec(t, pool, `insert into docs_settings (user_id, inline_enabled) values ($1::uuid, false)`, optedOut)
	exec(t, pool, `insert into docs_settings (user_id, inline_enabled) values ($1::uuid, true)`, optedIn)
	exec(t, pool, `insert into docs_settings (user_id, inline_enabled, storage_provider) values ($1::uuid, false, 'yandex')`, cloudOnly)
	exec(t, pool, `update users set deleted_at = now() where id = $1::uuid`, deleted)

	settings := `select u.tg_user_id::text, coalesce(s.inline_enabled::text, 'no row'), coalesce(s.storage_provider, '')
		from users u left join docs_settings s on s.user_id = u.id order by u.tg_user_id`
	want := [][]string{
		{"1", "true", ""},
		{"2", "false", ""},
		{"3", "true", ""},
		{"4", "false", "yandex"},
		{"5", "no row", ""},
	}
	steps := []struct {
		name string
		run  func() error
	}{
		{"up", func() error { _, err := provider.UpTo(ctx, inlineExplicit); return err }},
		{"down keeps the rows", func() error { _, err := provider.DownTo(ctx, inlineExplicit-1); return err }},
		{"up again", func() error { _, err := provider.UpTo(ctx, inlineExplicit); return err }},
	}
	for _, step := range steps {
		require.NoError(t, step.run(), step.name)
		require.Equal(t, want, queryRows(t, pool, settings), step.name)
	}
}

// documentReminders is 0021: the document_reminders table and its version sequence.
const documentReminders int64 = 21

// The reminders table comes and goes with its migration, and the down takes
// the scheduled reminder jobs with it (the restarted sequence would reuse their
// versions), leaving other jobs alone. The table accepts the leads the bot
// offers only, follows its document, and draws versions from the sequence.
func TestRemindersMigration_upDownUp(t *testing.T) {
	pool, provider := newProvider(t)
	ctx := t.Context()
	exists := func() bool {
		var ok bool
		require.NoError(t, pool.QueryRow(ctx,
			`select to_regclass('document_reminders') is not null and to_regclass('document_reminders_version_seq') is not null`).Scan(&ok))
		return ok
	}
	exec(t, pool, `insert into river_job (kind, args, queue, state) values
		('expiry_reminder', '{"Version": 1}', 'reminders', 'scheduled'),
		('storage_sync', '{}', 'drive_upload', 'available')`)
	jobs := `select kind from river_job order by id`
	steps := []struct {
		name     string
		run      func() error
		want     bool
		wantJobs [][]string
	}{
		{"down", func() error { _, err := provider.DownTo(ctx, documentReminders-1); return err }, false, [][]string{{"storage_sync"}}},
		{"up", func() error { _, err := provider.UpTo(ctx, documentReminders); return err }, true, [][]string{{"storage_sync"}}},
	}
	for _, step := range steps {
		require.NoError(t, step.run(), step.name)
		require.Equal(t, step.want, exists(), step.name)
		require.Equal(t, step.wantJobs, queryRows(t, pool, jobs), step.name)
	}

	var user, doc string
	require.NoError(t, pool.QueryRow(ctx, `insert into users (tg_user_id) values (1) returning id::text`).Scan(&user))
	require.NoError(t, pool.QueryRow(ctx,
		`insert into documents (user_id, status, kind, category, title, tg_file_id, tg_file_unique_id)
		 values ($1::uuid, 'saved', 'document', 'other', 'Паспорт', 'f', 'u') returning id::text`, user).Scan(&doc))
	insert := `insert into document_reminders (document_id, user_id, expires_on, lead_days, remind_at)
		values ($1::uuid, $2::uuid, '2027-12-31', $3, '2027-12-01 05:00Z')`
	_, err := pool.Exec(ctx, insert, doc, user, 5)
	require.Error(t, err, "a lead the bot does not offer")
	exec(t, pool, insert, doc, user, 30)
	exec(t, pool, `delete from documents where id = $1::uuid`, doc)
	require.Equal(t, [][]string{{"0"}}, queryRows(t, pool, `select count(*) from document_reminders`), "gone with its document")
}
