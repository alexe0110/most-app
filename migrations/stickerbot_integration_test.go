//go:build integration

package migrations_test

import (
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/db/dbtest"
	"github.com/alexe0110/most-app/migrations"
)

// mosaicUses is 0004 of the stickers set: payments.units, the attempts to make a
// mosaic and the product events.
const mosaicUses int64 = 4

// The migration only adds: the rows of the old schema stay as they are, the
// statements of the old version still work on the new one, and rolling back
// leaves payments and packs alone.
func TestMosaicUsesMigration_upDownUp(t *testing.T) {
	pool := dbtest.New(t)
	provider := setProvider(t, pool, migrations.Stickerbot())
	ctx := t.Context()
	_, err := provider.DownTo(ctx, mosaicUses-1)
	require.NoError(t, err)
	var user string
	require.NoError(t, pool.QueryRow(ctx, `insert into stickers.users (tg_user_id) values (1) returning id::text`).Scan(&user))
	oldVersion := func(suffix string) {
		t.Helper()
		exec(t, pool, `insert into stickers.packs (user_id, kind, name, title) values ($1::uuid, 'mosaic', $2, 't')`, user, "m"+suffix)
		exec(t, pool, `insert into stickers.payments (user_id, tg_user_id, charge_id, payload, amount, product, issue)
			values ($1::uuid, 1, $2, 'p', 99, 'pro30', null)`, user, "ch"+suffix)
		exec(t, pool, `update stickers.payments set period_start = now(), period_end = now() + interval '30 days' where charge_id = $1`, "ch"+suffix)
	}
	oldVersion("1")
	rows := `select charge_id, amount::text, (period_start is not null)::text from stickers.payments
		union all select name, title, kind from stickers.packs order by 1`
	steps := []struct {
		name string
		run  func() error
		want bool // the new tables exist
	}{
		{"up", func() error { _, err := provider.UpTo(ctx, mosaicUses); return err }, true},
		{"down", func() error { _, err := provider.DownTo(ctx, mosaicUses-1); return err }, false},
		{"up again", func() error { _, err := provider.UpTo(ctx, mosaicUses); return err }, true},
	}
	for _, step := range steps {
		require.NoError(t, step.run(), step.name)
		var got bool
		require.NoError(t, pool.QueryRow(ctx,
			`select to_regclass('stickers.mosaic_uses') is not null and to_regclass('stickers.events') is not null`).Scan(&got))
		require.Equal(t, step.want, got, step.name)
		require.Equal(t, [][]string{{"ch1", "99", "true"}, {"m1", "t", "mosaic"}}, queryRows(t, pool, rows), step.name)
	}
	oldVersion("2")
	require.Equal(t, [][]string{{"2"}}, queryRows(t, pool, `select count(*) from stickers.payments where units is null`))
}

// The tables refuse what the bot must never write: an attempt paid for from
// nowhere, settled halfway or sharing a pack, and a charge that buys both.
func TestMosaicUsesMigration_checks(t *testing.T) {
	pool := dbtest.New(t)
	ctx := t.Context()
	var user, pack string
	require.NoError(t, pool.QueryRow(ctx, `insert into stickers.users (tg_user_id) values (1) returning id::text`).Scan(&user))
	require.NoError(t, pool.QueryRow(ctx,
		`insert into stickers.packs (user_id, kind, name, title) values ($1::uuid, 'mosaic', 'm', 't') returning id::text`, user).Scan(&pack))
	pay := `insert into stickers.payments (tg_user_id, charge_id, payload, amount, units, period_start, period_end)
		values (1, $1, 'p', 49, $2, $3::timestamptz, $3::timestamptz)`
	exec(t, pool, pay, "lot", 5, nil)
	attempts := []struct {
		name, source, status string
		paid, packed         bool
		settled              bool
		ok                   bool
	}{
		{name: "free, reserved", source: "free", status: "reserved", ok: true},
		{name: "paid, reserved", source: "paid", status: "reserved", paid: true, ok: true},
		{name: "pro, released", source: "pro", status: "released", settled: true, ok: true},
		{name: "free, committed", source: "free", status: "committed", packed: true, settled: true, ok: true},
		{name: "a second one with the same pack", source: "free", status: "committed", packed: true, settled: true},
		{name: "paid without a purchase", source: "paid", status: "reserved"},
		{name: "free with a purchase", source: "free", status: "reserved", paid: true},
		{name: "committed without a pack", source: "free", status: "committed", settled: true},
		{name: "reserved with a pack", source: "free", status: "reserved", packed: true},
		{name: "released without a time", source: "free", status: "released"},
		{name: "an unknown source", source: "gift", status: "reserved"},
		{name: "an unknown status", source: "free", status: "lost", settled: true},
	}
	for _, tt := range attempts {
		t.Run(tt.name, func(t *testing.T) {
			_, err := pool.Exec(ctx, `insert into stickers.mosaic_uses
				(id, user_id, source, status, set_name, title, cols, rows, created_at, payment_id, pack_id, settled_at)
				values (gen_random_uuid(), $1::uuid, $2, $3, gen_random_uuid()::text, 't', 2, 1, now(),
				        (select id from stickers.payments where $4), case when $5 then $6::uuid end, case when $7 then now() end)`,
				user, tt.source, tt.status, tt.paid, tt.packed, pack, tt.settled)
			requireAccepted(t, err, tt.ok)
		})
	}
	charges := []struct {
		name  string
		units any
		start any
		ok    bool
	}{
		{name: "mosaics", units: 1, ok: true},
		{name: "a Pro period", start: "2026-01-01", ok: true},
		{name: "neither", ok: true},
		{name: "no mosaics", units: 0},
		{name: "mosaics and a Pro period", units: 1, start: "2026-01-01"},
	}
	for _, tt := range charges {
		t.Run(tt.name, func(t *testing.T) {
			_, err := pool.Exec(ctx, pay, tt.name, tt.units, tt.start)
			requireAccepted(t, err, tt.ok)
		})
	}

	exec(t, pool, `delete from stickers.users where id = $1::uuid`, user)
	require.Equal(t, [][]string{{"0"}}, queryRows(t, pool, `select count(*) from stickers.mosaic_uses`), "gone with the user")
}

// requireAccepted checks whether a constraint of the table let a row in.
func requireAccepted(t *testing.T, err error, ok bool) {
	t.Helper()
	if ok {
		require.NoError(t, err)
		return
	}
	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	require.Contains(t, []string{"23505", "23514"}, pgErr.Code, "a unique or a check violation")
}
