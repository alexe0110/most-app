//go:build integration

package postgres_test

import (
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/db/dbtest"
)

// stickerQueries reads docs/metrics_stickers.sql as its named queries.
func stickerQueries(t *testing.T) map[string]string {
	t.Helper()
	raw, err := os.ReadFile("../../../docs/metrics_stickers.sql")
	require.NoError(t, err)
	queries := dbtest.NamedQueries(string(raw))
	require.NotEmpty(t, queries)
	return queries
}

// seedStickerMetrics writes the bot's users, packs, payments, mosaic attempts and
// events, all a day old unless said otherwise.
func seedStickerMetrics(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx := t.Context()
	exec := func(sql string, args ...any) {
		_, err := pool.Exec(ctx, sql, args...)
		require.NoError(t, err)
	}
	var a, b, c string
	for tgID, id := range map[int64]*string{1: &a, 2: &b, 3: &c} {
		require.NoError(t, pool.QueryRow(ctx,
			`insert into stickers.users (tg_user_id) values ($1) returning id::text`, tgID).Scan(id))
	}
	// a: a sticker pack, a mosaic, a deleted mosaic and an old pack; b: a sticker
	// pack; c: nothing.
	exec(`insert into stickers.packs (user_id, kind, name, title, created_at, deleted_at) values
		($1, 'stickers', 'p1', 't', now() - interval '1 day', null),
		($1, 'mosaic', 'p2', 't', now() - interval '1 day', null),
		($1, 'mosaic', 'p3', 't', now() - interval '1 day', now()),
		($1, 'stickers', 'p4', 't', now() - interval '100 days', null),
		($2, 'stickers', 'p5', 't', now() - interval '1 day', null)`, a, b)
	// Payer 1: two grants, one refunded, and an old one. Payer 2: a grant and a
	// legacy charge. Payers 3, 4 and 6: charges that granted nothing (4's refunded).
	// Payer 5: a refund confirmed before its charge was recorded.
	exec(`insert into stickers.payments
		(user_id, tg_user_id, charge_id, payload, amount, product, issue, period_start, period_end, refunded_at, created_at) values
		($1, 1, 'ch1', 'pro30:1', 99, 'pro30', null, now() - interval '1 day', now() + interval '29 days', null, now() - interval '1 day'),
		($1, 1, 'ch2', 'pro30:1', 99, 'pro30', null, now() - interval '1 day', now(), now(), now() - interval '1 day'),
		($1, 1, 'ch8', 'pro30:1', 99, 'pro30', null, now() - interval '100 days', now() - interval '70 days', null, now() - interval '100 days'),
		($2, 2, 'ch3', 'pro30:2', 99, 'pro30', null, now() - interval '1 day', now() + interval '29 days', null, now() - interval '1 day'),
		($2, 2, 'ch7', 'pro30', 99, null, null, null, null, null, now() - interval '1 day'),
		($3, 3, 'ch4', 'other:3', 50, null, 'unknown_offer', null, null, null, now() - interval '1 day'),
		(null, 4, 'ch5', 'pro30:4', 99, 'pro30', 'no_profile', null, null, now(), now() - interval '1 day'),
		(null, 6, 'ch9', 'pro30:1', 99, 'pro30', 'payer_mismatch', null, null, null, now() - interval '1 day'),
		(null, 5, 'ch6', '', 0, null, null, null, null, now(), now() - interval '1 day')`, a, b, c)
	// Payer 1 also bought mosaics: five, one refunded unused, and five more with a
	// profile deleted since.
	exec(`insert into stickers.payments
		(user_id, tg_user_id, charge_id, payload, amount, product, units, refunded_at, created_at) values
		($1, 1, 'm1', 'p', 49, 'mosaic5', 5, null, now() - interval '1 day'),
		($1, 1, 'm2', 'p', 15, 'mosaic1', 1, now(), now() - interval '1 day'),
		(null, 1, 'm3', 'p', 49, 'mosaic5', 5, null, now() - interval '1 day')`, a)
	// a: a paid mosaic, a free one deleted later, a paid attempt that failed and one
	// not settled yet; b: an attempt with Pro and an old one.
	exec(`insert into stickers.mosaic_uses
		(id, user_id, source, payment_id, status, set_name, title, cols, rows, pack_id, created_at, settled_at)
		select gen_random_uuid(), v.user_id::uuid, v.source, p.id, v.status, v.set_name, 't', 2, 1, k.id,
		       now() - make_interval(days => v.days), case when v.status <> 'reserved' then now() end
		from (values
			($1, 'paid', 'm1', 'committed', 'p2', 1),
			($1, 'free', null, 'committed', 'p3', 1),
			($1, 'paid', 'm1', 'released', 's1', 1),
			($1, 'paid', 'm1', 'reserved', 's2', 1),
			($2, 'pro', null, 'released', 's3', 1),
			($2, 'free', null, 'released', 's4', 100)
		) as v (user_id, source, charge_id, status, set_name, days)
			left join stickers.payments p on p.charge_id = v.charge_id
			left join stickers.packs k on k.name = v.set_name`, a, b)
	exec(`insert into stickers.events (user_id, name, props, created_at)
		select v.user_id::uuid, v.name, v.props::jsonb, now() - make_interval(days => v.days)
		from (values
			($1, 'mosaic_offered', '{}', 1),
			($1, 'mosaic_offered', '{}', 1),
			($1, 'free_limit_hit', '{}', 1),
			($1, 'invoice_sent', '{"entry": "limit", "product": "mosaic5"}', 1),
			($1, 'invoice_sent', '{"entry": "limit", "product": "mosaic5"}', 1),
			($2, 'mosaic_offered', '{}', 1),
			($2, 'invoice_sent', '{"product": "pro30"}', 1),
			($2, 'free_limit_hit', '{}', 100),
			(null, 'checkout_rejected', '{"reason": "stale_offer"}', 1),
			(null, 'checkout_rejected', '{"reason": "stale_offer"}', 1),
			(null, 'checkout_rejected', '{"reason": "unavailable"}', 1)
		) as v (user_id, name, props, days)`, a, b)
}

// withoutWeek drops the week column: every seeded row of a 12-week window is in
// one week, which one depends on today.
func withoutWeek(rows []map[string]any) []map[string]any {
	for _, r := range rows {
		delete(r, "week")
	}
	return rows
}

// stickerMetricRows are the expected rows of every query over seedStickerMetrics.
func stickerMetricRows() map[string][]map[string]any {
	return map[string][]map[string]any{
		// The old pack is outside the window; a deleted mosaic was still made.
		"packs_weekly": {{"sticker_packs": 2.0, "mosaics": 2.0, "creators": 2.0}},
		"pack_users":   {{"users": 3.0, "users_with_pack": 2.0, "users_with_sticker_pack": 2.0, "users_with_mosaic": 1.0}},
		"mosaics_weekly": {
			{"source": "free", "attempts": 1.0, "made": 1.0, "not_made": 0.0, "unsettled": 0.0, "users": 1.0},
			{"source": "paid", "attempts": 3.0, "made": 1.0, "not_made": 1.0, "unsettled": 1.0, "users": 1.0},
			{"source": "pro", "attempts": 1.0, "made": 0.0, "not_made": 1.0, "unsettled": 0.0, "users": 1.0},
		},
		"mosaic_purchases": {
			{"product": "mosaic1", "purchases": 1.0, "units": 1.0, "used_units": 0.0, "unused_units": 0.0, "revoked_units": 1.0, "unlinked_units": 0.0},
			{"product": "mosaic5", "purchases": 2.0, "units": 10.0, "used_units": 2.0, "unused_units": 3.0, "revoked_units": 0.0, "unlinked_units": 5.0},
		},
		// c paid for nothing we sell: charged, so a payer. The rejections have no user.
		"purchase_funnel": {{"offered": 2.0, "made": 1.0, "limit_hit": 1.0, "invoiced": 2.0, "payers": 3.0}},
		"invoices_weekly": {
			{"product": "mosaic5", "entry": "limit", "invoices": 2.0, "users": 1.0},
			{"product": "pro30", "entry": "(none)", "invoices": 1.0, "users": 1.0},
		},
		"checkout_rejections": {{"reason": "stale_offer", "rejections": 2.0}, {"reason": "unavailable", "rejections": 1.0}},
		// The refund marker has no amount to count; the old grant is outside the window.
		"payments_weekly": {
			{"product": "mosaic1", "payments": 1.0, "settled_payments": 0.0, "payers": 1.0, "gross_xtr": 15.0, "refunded_xtr": 15.0, "net_xtr": 0.0},
			{"product": "mosaic5", "payments": 2.0, "settled_payments": 2.0, "payers": 1.0, "gross_xtr": 98.0, "refunded_xtr": 0.0, "net_xtr": 98.0},
			// The locale of the postgres image, en_US.utf8, skips the parentheses when it sorts.
			{"product": "(none)", "payments": 2.0, "settled_payments": 2.0, "payers": 2.0, "gross_xtr": 149.0, "refunded_xtr": 0.0, "net_xtr": 149.0},
			{"product": "pro30", "payments": 5.0, "settled_payments": 3.0, "payers": 4.0, "gross_xtr": 495.0, "refunded_xtr": 198.0, "net_xtr": 297.0},
		},
		"payment_outcomes": {
			{"outcome": "granted", "payments": 6.0, "refunded": 2.0, "open_cases": 0.0}, // three of Pro, three of mosaics
			{"outcome": "legacy", "payments": 1.0, "refunded": 0.0, "open_cases": 0.0},
			{"outcome": "no_profile", "payments": 1.0, "refunded": 1.0, "open_cases": 0.0}, // refunded: the case is closed
			{"outcome": "payer_mismatch", "payments": 1.0, "refunded": 0.0, "open_cases": 1.0},
			{"outcome": "refund_marker", "payments": 1.0, "refunded": 1.0, "open_cases": 0.0},
			{"outcome": "unknown_offer", "payments": 1.0, "refunded": 0.0, "open_cases": 1.0},
		},
		// Payers 1 and 2 bought again, 3, 4 and 6 once; 4's only charge was refunded,
		// 1 keeps four of six. Payer 5 has no recorded charge.
		"repeat_purchasers": {{
			"payers": 5.0, "repeat_payers": 2.0, "repeat_pct": 40.0,
			"settled_payers": 4.0, "repeat_settled_payers": 2.0, "repeat_settled_pct": 50.0,
		}},
	}
}

// TestStickerMetrics runs every query of docs/metrics_stickers.sql: on seeded
// rows, on an empty bot (zero counts, empty rates) and on a database where the bot
// never ran, which has no stickers schema: there every query fails rather than
// showing zero.
func TestStickerMetrics(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*testing.T, *pgxpool.Pool)
		want  map[string][]map[string]any // nil: every query fails
	}{
		{"seeded", seedStickerMetrics, stickerMetricRows()},
		{"no rows", func(*testing.T, *pgxpool.Pool) {}, map[string][]map[string]any{
			"packs_weekly": nil, "payments_weekly": nil, "payment_outcomes": nil, "mosaics_weekly": nil,
			"mosaic_purchases": nil, "purchase_funnel": nil, "invoices_weekly": nil, "checkout_rejections": nil,
			"pack_users": {{"users": 0.0, "users_with_pack": 0.0, "users_with_sticker_pack": 0.0, "users_with_mosaic": 0.0}},
			"repeat_purchasers": {{
				"payers": 0.0, "repeat_payers": 0.0, "repeat_pct": nil,
				"settled_payers": 0.0, "repeat_settled_payers": 0.0, "repeat_settled_pct": nil,
			}},
		}},
		{"no schema", func(t *testing.T, pool *pgxpool.Pool) {
			_, err := pool.Exec(t.Context(), "drop schema stickers cascade")
			require.NoError(t, err)
		}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := newPool(t)
			tt.setup(t, pool)
			queries := stickerQueries(t)
			if tt.want != nil {
				require.Len(t, tt.want, len(queries), "every query has its expected rows")
			}
			for name, query := range queries {
				t.Run(name, func(t *testing.T) {
					rows, err := dbtest.QueryJSON(t.Context(), pool, query)
					if tt.want == nil {
						var pgErr *pgconn.PgError
						require.ErrorAs(t, err, &pgErr)
						require.Equal(t, "42P01", pgErr.Code, "undefined_table")
						return
					}
					require.NoError(t, err)
					want, ok := tt.want[name]
					require.True(t, ok, "no expected rows for %s", name)
					require.Equal(t, want, withoutWeek(rows))
				})
			}
		})
	}
}

// The financial queries count each row as one payment: that holds because a
// charge id is stored once.
func TestStickerMetrics_chargeIsStoredOnce(t *testing.T) {
	pool := newPool(t)
	insert := `insert into stickers.payments (tg_user_id, charge_id, payload, amount) values (1, 'ch', 'pro30:1', 99)`
	_, err := pool.Exec(t.Context(), insert)
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), insert)
	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	require.Equal(t, "23505", pgErr.Code, "unique_violation")
}
