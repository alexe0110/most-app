//go:build integration

package postgres_test

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/db/dbtest"
)

// metricQueries reads docs/metrics.sql as its named queries.
func metricQueries(t *testing.T) map[string]string {
	t.Helper()
	raw, err := os.ReadFile("../../../docs/metrics.sql")
	require.NoError(t, err)
	queries := dbtest.NamedQueries(string(raw))
	require.NotEmpty(t, queries)
	return queries
}

// runMetric runs a metrics query and returns its rows as JSON objects, so numeric
// columns compare as plain numbers.
func runMetric(t *testing.T, pool *pgxpool.Pool, query string) []map[string]any {
	t.Helper()
	rows, err := dbtest.QueryJSON(t.Context(), pool, query)
	require.NoError(t, err)
	return rows
}

// sum adds up a numeric column over all rows, so a check does not depend on which
// week a seeded event happens to fall into.
func sum(rows []map[string]any, col string) float64 {
	var total float64
	for _, r := range rows {
		if v, ok := r[col].(float64); ok {
			total += v
		}
	}
	return total
}

// sumBy is sum per value of the key columns, joined with "|"; null is "".
func sumBy(rows []map[string]any, col string, keyCols ...string) map[string]float64 {
	out := map[string]float64{}
	for _, r := range rows {
		parts := make([]string, 0, len(keyCols))
		for _, k := range keyCols {
			v := ""
			if r[k] != nil {
				v = fmt.Sprint(r[k])
			}
			parts = append(parts, v)
		}
		v, _ := r[col].(float64)
		out[strings.Join(parts, "|")] += v
	}
	return out
}

// requireRow checks columns of one row given as name, value pairs; a nil value
// means the column is null: no one is eligible yet, which is not zero.
func requireRow(t *testing.T, row map[string]any, pairs ...any) {
	t.Helper()
	for i := 0; i+1 < len(pairs); i += 2 {
		col := pairs[i].(string)
		if pairs[i+1] == nil {
			require.Nil(t, row[col], col)
			continue
		}
		require.EqualValues(t, pairs[i+1], row[col], col)
	}
}

// seedEvents writes the users and events behind the product metrics; ago is how
// long before now an event happened:
//   - u1 (ad_1) starts 40 days ago, saves the next day and the day after, opens a
//     card, connects a cloud before providers were recorded, comes back on days 1,
//     7 and 30 and in weeks 2–4, and connects Yandex Disk once its window is over;
//   - u2 (ad_1) starts the same day and never returns;
//   - u3 (no source) starts two days ago and does everything the next day: too
//     fresh for any rate;
//   - u4 (ad_old) first came 100 days ago, outside every window, and is back with
//     another link;
//   - u5 (no source) starts 31 days ago, saves the next day, connects Yandex Disk
//     and does not come back.
func seedEvents(t *testing.T, pool *pgxpool.Pool) map[string]string {
	t.Helper()
	ctx := t.Context()
	users := map[string]string{}
	for i, source := range []any{"ad_1", "ad_1", nil, "ad_old", nil} {
		var id string
		require.NoError(t, pool.QueryRow(ctx,
			`insert into users (tg_user_id, source) values ($1, $2) returning id::text`, i+1, source).Scan(&id))
		users[fmt.Sprintf("u%d", i+1)] = id
	}
	ev := func(user, name, props, ago string) {
		var uid any // "" is an anonymous event
		if user != "" {
			uid = users[user]
		}
		_, err := pool.Exec(ctx,
			`insert into events (user_id, bot, name, props, created_at) values ($1::uuid, 'docs', $2, $3::jsonb, now() - $4::interval)`,
			uid, name, props, ago)
		require.NoError(t, err)
	}
	ev("u1", "start", `{"source":"ad_1","new":true}`, "40 days")
	ev("u1", "doc_saved", `{"category":"passport","kind":"photo"}`, "39 days")
	ev("u1", "doc_saved", `{"category":"other","kind":"document"}`, "38 days")
	ev("u1", "doc_opened", `{}`, "37 days")
	ev("u1", "drive_connected", `{}`, "36 days")
	ev("u1", "search", `{}`, "33 days")
	ev("u1", "doc_opened", `{}`, "20 days")
	ev("u1", "convert_done", `{"operation":"pdf_rotate"}`, "20 days")
	ev("u1", "search", `{"empty":true}`, "10 days")
	ev("u1", "search", `{"empty":false}`, "10 days")
	ev("u1", "drive_connected", `{"provider":"yandex"}`, "5 days")
	ev("u2", "start", `{"source":"ad_1","new":true}`, "40 days")
	ev("u3", "start", `{"new":true}`, "2 days")
	ev("u3", "doc_saved", `{"category":"other","kind":"document"}`, "1 day")
	ev("u3", "inline_sent", `{}`, "1 day")
	ev("u3", "convert_done", `{"operation":"compress","entry":"standalone"}`, "1 day")
	ev("u3", "convert_done", `{"operation":"compress","entry":"standalone"}`, "1 day")
	ev("u3", "convert_done", `{"operation":"album_pdf","entry":"document"}`, "1 day")
	ev("u3", "export", `{}`, "1 day")
	ev("u3", "search", `{"empty":true}`, "1 day")
	ev("u3", "drive_connected", `{"provider":"yandex"}`, "1 day")
	ev("u3", "tools_offer", `{"entry":"convert"}`, "1 day")
	ev("u3", "tools_offer", `{"entry":"convert"}`, "1 day")
	ev("u4", "start", `{"source":"ad_old","new":true}`, "100 days")
	ev("u4", "start", `{"source":"ad_2","new":false}`, "3 days")
	ev("u5", "start", `{"new":true}`, "31 days")
	ev("u5", "doc_saved", `{"category":"other","kind":"photo"}`, "30 days")
	ev("u5", "drive_connected", `{"provider":"yandex"}`, "29 days")
	ev("u5", "convert_done", `{"operation":"pdf_merge","entry":"document"}`, "29 days")
	ev("u5", "search", `{"empty":false}`, "29 days")
	ev("u5", "tools_offer", `{"entry":"help"}`, "29 days")
	ev("u4", "tools_offer", `{"entry":"help"}`, "100 days")
	ev("", "data_deleted", `{}`, "1 day")
	return users
}

// seedState writes the current state the cloud, backup, queue and support queries
// read. The sixth user has deleted their data: nothing of theirs counts.
func seedState(t *testing.T, pool *pgxpool.Pool, users map[string]string) {
	t.Helper()
	ctx := t.Context()
	exec := func(sql string, args ...any) {
		_, err := pool.Exec(ctx, sql, args...)
		require.NoError(t, err)
	}
	var gone string
	require.NoError(t, pool.QueryRow(ctx,
		`insert into users (tg_user_id, deleted_at) values (6, now()) returning id::text`).Scan(&gone))
	u1, u2, u3, u5 := users["u1"], users["u2"], users["u3"], users["u5"]
	exec(`insert into integrations (user_id, bot, provider, status) values
		($1, 'docs', 'google', 'revoked'), ($2, 'docs', 'yandex', 'active'), ($3, 'docs', 'yandex', 'active'),
		($4, 'other', 'google', 'active'), ($5, 'docs', 'google', 'active')`, u1, u3, u5, u2, gone)
	exec(`insert into docs_settings (user_id, storage_provider) values ($1, 'google'), ($2, 'yandex')`, u1, u5)
	exec(`insert into documents (user_id, status, category, title, tg_file_id, tg_file_unique_id, kind,
		                       backup_status, backup_reason, remote_id, backup_provider, sync_status) values
		($1, 'saved', 'other', 't', 'f1', 'q1', 'photo', 'backed_up', null, 'r1', 'google', 'ok'),
		($1, 'saved', 'other', 't', 'f2', 'q2', 'photo', 'backed_up', null, 'r2', 'google', 'missing'),
		($1, 'saved', 'other', 't', 'f3', 'q3', 'photo', 'failed', 'revoked', null, null, 'ok'),
		($1, 'saved', 'other', 't', 'f4', 'q4', 'photo', 'backed_up', null, 'r4', 'yandex', 'ok'),
		($2, 'saved', 'other', 't', 'f5', 'q5', 'photo', 'pending', null, null, null, 'ok'),
		($3, 'saved', 'other', 't', 'f6', 'q6', 'photo', 'none', null, null, null, 'ok'),
		($3, 'pending', 'other', 't', 'f7', 'q7', 'photo', 'none', null, null, null, 'ok'),
		($4, 'saved', 'other', 't', 'f8', 'q8', 'photo', 'none', null, null, null, 'ok')`, u1, u5, u3, gone)
	// Ready: an upload available for 10 minutes and a retry due a minute ago; a retry
	// due in an hour waits. Two uploads finished in 10 and 20 s today, one two days ago.
	exec(`insert into river_job (kind, args, queue, state, scheduled_at, attempted_at, finalized_at) values
		('upload_document', '{}', 'drive_upload', 'available', now() - interval '10 minutes', null, null),
		('upload_document', '{}', 'drive_upload', 'retryable', now() - interval '1 minute', now() - interval '2 minutes', null),
		('upload_document', '{}', 'drive_upload', 'scheduled', now() + interval '1 hour', null, null),
		('upload_document', '{}', 'drive_upload', 'running', now() - interval '6 minutes', now() - interval '5 minutes', null),
		('upload_document', '{}', 'drive_upload', 'completed', now() - interval '2 minutes', now() - interval '90 seconds', now() - interval '80 seconds'),
		('upload_document', '{}', 'drive_upload', 'completed', now() - interval '2 minutes', now() - interval '90 seconds', now() - interval '70 seconds'),
		('upload_document', '{}', 'drive_upload', 'completed', now() - interval '3 days', now() - interval '3 days', now() - interval '2 days'),
		('upload_document', '{}', 'drive_upload', 'discarded', now() - interval '1 day', now() - interval '1 day', now() - interval '1 day'),
		('upload_document', '{}', 'drive_upload', 'discarded', now() - interval '9 days', now() - interval '9 days', now() - interval '8 days'),
		('purge_users', '{}', 'default', 'available', now() - interval '1 second', null, null)`)
	// u1 sent two requests, one of them with a copy; u3 one, and an old one outside the window.
	twoMessages := uuid.NewString()
	exec(`insert into feedback_messages (feedback_id, user_id, chat_id, chat_message_id, created_at) values
		($1, $2, 1, 1, now() - interval '1 day'), ($1, $2, 1, 2, now() - interval '1 day'),
		($3, $2, 1, 3, now() - interval '1 day'), ($4, $5, 1, 4, now() - interval '1 day'),
		($6, $5, 1, 5, now() - interval '100 days')`,
		twoMessages, u1, uuid.NewString(), uuid.NewString(), u3, uuid.NewString())
}

// metricChecks are the expected numerators and denominators of every query over
// seedEvents and seedState. Cohort rows come newest week first: u3's, u5's, u1's.
func metricChecks() map[string]func(t *testing.T, rows []map[string]any) {
	return map[string]func(t *testing.T, rows []map[string]any){
		"sources_daily": func(t *testing.T, rows []map[string]any) {
			require.Len(t, rows, 1, "only the start two days ago is within 30 days")
			requireRow(t, rows[0], "source", "(none)", "new_users", 1)
		},
		"sources_weekly": func(t *testing.T, rows []map[string]any) {
			require.Equal(t, map[string]float64{"ad_1": 2, "(none)": 2}, sumBy(rows, "new_users", "source"),
				"u4's first start is too old, and coming back with ad_2 is not new")
		},
		"activation": func(t *testing.T, rows []map[string]any) {
			require.Len(t, rows, 3)
			requireRow(t, rows[0], "new_users", 1, "eligible_users", 0, "activated_users", 0, "activated_pct", nil)
			requireRow(t, rows[1], "new_users", 1, "eligible_users", 1, "activated_users", 1, "activated_pct", 100)
			requireRow(t, rows[2], "new_users", 2, "eligible_users", 2, "activated_users", 1, "activated_pct", 50)
		},
		"first_retrieval": func(t *testing.T, rows []map[string]any) {
			require.Len(t, rows, 3)
			requireRow(t, rows[0], "savers", 1, "eligible_users", 0, "retrieved_users", 0, "retrieved_pct", nil)
			requireRow(t, rows[1], "savers", 1, "eligible_users", 1, "retrieved_users", 0, "retrieved_pct", 0)
			requireRow(t, rows[2], "savers", 1, "eligible_users", 1, "retrieved_users", 1, "retrieved_pct", 100)
		},
		"repeat_use": func(t *testing.T, rows []map[string]any) {
			require.Len(t, rows, 3)
			requireRow(t, rows[0], "savers", 1, "eligible_users", 0, "repeat_users", 0, "repeat_pct", nil)
			requireRow(t, rows[1], "savers", 1, "eligible_users", 1, "repeat_users", 0, "repeat_pct", 0)
			requireRow(t, rows[2], "savers", 1, "eligible_users", 1, "repeat_users", 1, "repeat_pct", 100)
		},
		"retention": func(t *testing.T, rows []map[string]any) {
			require.Len(t, rows, 3)
			// u3 came back on day 1, days 7 and 30 have not happened yet.
			requireRow(t, rows[0], "new_users", 1, "d1_pct", 100, "d7_pct", nil, "d30_pct", nil)
			// u5 came back on day 1 only.
			requireRow(t, rows[1], "new_users", 1, "d1_pct", 100, "d7_pct", 0, "d30_pct", 0)
			// u1 returned on days 1, 7 and 30; u2 never did.
			requireRow(t, rows[2], "new_users", 2, "d1_pct", 50, "d7_pct", 50, "d30_pct", 50)
		},
		"feature_usage": func(t *testing.T, rows []map[string]any) {
			require.EqualValues(t, 1, sum(rows, "inline_sent_users"))
			require.EqualValues(t, 3, sum(rows, "convert_done_users"))
			require.EqualValues(t, 1, sum(rows, "export_users"))
			require.EqualValues(t, 4, sum(rows, "search_users"), "u1 searched in two different weeks, u3 and u5 in one")
		},
		"search_results": func(t *testing.T, rows []map[string]any) {
			require.EqualValues(t, 5, sum(rows, "searches"))
			require.EqualValues(t, 4, sum(rows, "recorded_searches"))
			require.EqualValues(t, 1, sum(rows, "unrecorded_searches"), "the old search without an outcome")
			require.EqualValues(t, 2, sum(rows, "empty_searches"))
			require.EqualValues(t, 2, sum(rows, "empty_search_users"))
			requireRow(t, rows[0], "searches", 1, "empty_searches", 1, "empty_pct", 100)
			requireRow(t, rows[1], "searches", 2, "recorded_searches", 2, "empty_searches", 1, "empty_pct", 50)
		},
		"conversions": func(t *testing.T, rows []map[string]any) {
			require.Equal(t, map[string]float64{"document": 2, "standalone": 2, "(unrecorded)": 1}, sumBy(rows, "conversions", "entry"))
			require.Equal(t, map[string]float64{"document": 2, "standalone": 1, "(unrecorded)": 1}, sumBy(rows, "users", "entry"),
				"u3's two standalone conversions are one user")
		},
		"tools_offers": func(t *testing.T, rows []map[string]any) {
			require.Equal(t, map[string]float64{"convert": 2, "help": 1}, sumBy(rows, "opened", "entry"), "u4's was too long ago")
			require.Equal(t, map[string]float64{"convert": 1, "help": 1}, sumBy(rows, "users", "entry"), "u3 opened it twice")
		},
		"cloud_funnel": func(t *testing.T, rows []map[string]any) {
			require.Equal(t, map[string]float64{"google": 3, "yandex": 3}, sumBy(rows, "savers", "provider"))
			require.Equal(t, map[string]float64{"google": 2, "yandex": 2}, sumBy(rows, "eligible_users", "provider"))
			// Google: u1's connection recorded without a provider. Yandex: u5's; u1's came
			// after the window and u3's cohort is not ripe yet.
			require.Equal(t, map[string]float64{"google": 1, "yandex": 1}, sumBy(rows, "connected_users", "provider"))
			require.Equal(t, map[string]float64{"google": 100, "yandex": 0}, sumBy(rows[len(rows)-2:], "connected_pct", "provider"),
				"u1's week")
		},
		"cloud_connections": func(t *testing.T, rows []map[string]any) {
			require.Equal(t, map[string]float64{"google|revoked": 1, "yandex|active": 2}, sumBy(rows, "users", "provider", "status"))
		},
		"backup_outcomes": func(t *testing.T, rows []map[string]any) {
			require.Equal(t, map[string]float64{
				"google|backed_up||ok": 1, "google|backed_up||missing": 1, "google|failed|revoked|": 1,
				"yandex|backed_up||ok": 1, "yandex|pending||": 1, "(none)|none||": 1,
			}, sumBy(rows, "documents", "provider", "backup_status", "backup_reason", "sync_status"))
		},
		"jobs_ready": func(t *testing.T, rows []map[string]any) {
			require.Len(t, rows, 2)
			requireRow(t, rows[0], "queue", "default", "ready_jobs", 1)
			requireRow(t, rows[1], "queue", "drive_upload", "ready_jobs", 2)
			require.InDelta(t, 600, rows[1]["oldest_ready_seconds"], 30, "the available upload, not the one due in an hour")
		},
		"jobs_recent": func(t *testing.T, rows []map[string]any) {
			require.Len(t, rows, 1)
			requireRow(t, rows[0], "kind", "upload_document", "running_jobs", 1, "completed_24h", 2,
				"p50_seconds", 15, "p95_seconds", 19.5, "discarded_7d", 1)
			require.InDelta(t, 300, rows[0]["oldest_running_seconds"], 30)
		},
		"support_weekly": func(t *testing.T, rows []map[string]any) {
			require.Len(t, rows, 1)
			requireRow(t, rows[0], "requests", 3, "users", 2)
		},
	}
}

func TestMetrics(t *testing.T) {
	pool := dbtest.New(t)
	seedState(t, pool, seedEvents(t, pool))
	queries := metricQueries(t)
	checks := metricChecks()

	require.ElementsMatch(t, slices.Collect(maps.Keys(queries)), slices.Collect(maps.Keys(checks)),
		"every query in docs/metrics.sql runs and has its expected numbers")
	for name, check := range checks {
		t.Run(name, func(t *testing.T) {
			check(t, runMetric(t, pool, queries[name]))
		})
	}
}

// Retention counts day N once it is over by UTC: a user whose day N is today is
// in neither the numerator nor the denominator, one whose day N was yesterday is
// in both. Which week a cohort row is does not matter: every row with a value
// must have the expected one.
func TestMetrics_retentionCountsFinishedDaysOnly(t *testing.T) {
	type visit struct{ start, back string } // how long ago; back "" never came back
	tests := []struct {
		name   string
		visits []visit // one new user each
		col    string
		want   any // the column in every cohort row that has a value; nil: in none
	}{
		{"day 1 is today", []visit{{"1 day", "0 seconds"}}, "d1_pct", nil},
		{"day 1 was yesterday", []visit{{"2 days", "1 day"}}, "d1_pct", 100},
		{"day 30 is today", []visit{{"30 days", "0 seconds"}}, "d30_pct", nil},
		{"day 30 was yesterday", []visit{{"31 days", "1 day"}}, "d30_pct", 100},
		{"a return on today's day 1 does not lift a finished cohort", []visit{{"2 days", ""}, {"1 day", "0 seconds"}}, "d1_pct", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := dbtest.New(t)
			ctx := t.Context()
			ev := func(user, name, props, ago string) {
				_, err := pool.Exec(ctx,
					`insert into events (user_id, bot, name, props, created_at) values ($1::uuid, 'docs', $2, $3::jsonb, now() - $4::interval)`,
					user, name, props, ago)
				require.NoError(t, err)
			}
			for i, v := range tt.visits {
				var user string
				require.NoError(t, pool.QueryRow(ctx, `insert into users (tg_user_id) values ($1) returning id::text`, i+1).Scan(&user))
				ev(user, "start", `{"new":true}`, v.start)
				if v.back != "" {
					ev(user, "search", `{}`, v.back)
				}
			}

			rows := runMetric(t, pool, metricQueries(t)["retention"])

			require.NotEmpty(t, rows)
			var got []any
			for _, r := range rows {
				if r[tt.col] != nil {
					got = append(got, r[tt.col])
				}
			}
			if tt.want == nil {
				require.Empty(t, got)
				return
			}
			require.NotEmpty(t, got)
			for _, v := range got {
				require.EqualValues(t, tt.want, v)
			}
		})
	}
}

// Without a new user's start event no metric invents rows or divides by zero.
// A start that is not the user's first (a user who existed before tracking, or whose
// first start has expired) is no new user, even when it is the only start event left.
func TestMetrics_noNewUsersMeansNoRows(t *testing.T) {
	notNewStart := func(t *testing.T, pool *pgxpool.Pool) {
		ctx := t.Context()
		var user string
		require.NoError(t, pool.QueryRow(ctx, `insert into users (tg_user_id) values (1) returning id::text`).Scan(&user))
		_, err := pool.Exec(ctx,
			`insert into events (user_id, bot, name, props) values ($1::uuid, 'docs', 'start', '{"new":false}')`, user)
		require.NoError(t, err)
	}
	tests := []struct {
		name    string
		seed    func(*testing.T, *pgxpool.Pool)
		metrics []string // nil means every metric
	}{
		{"empty tables", func(*testing.T, *pgxpool.Pool) {}, nil},
		{"a start that is not new", notNewStart, []string{
			"sources_daily", "sources_weekly", "activation", "first_retrieval", "repeat_use", "retention", "cloud_funnel",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := dbtest.New(t)
			tt.seed(t, pool)
			for name, query := range metricQueries(t) {
				if tt.metrics != nil && !slices.Contains(tt.metrics, name) {
					continue
				}
				t.Run(name, func(t *testing.T) {
					require.Empty(t, runMetric(t, pool, query))
				})
			}
		})
	}
}

// New users are counted from their own docs start events marked new: anonymous events, another
// bot's start and a deleted user with no events left add nothing.
func TestMetrics_newUsersCountOnlyTheirOwnDocsStarts(t *testing.T) {
	pool := dbtest.New(t)
	ctx := t.Context()
	var active, other string
	require.NoError(t, pool.QueryRow(ctx, `insert into users (tg_user_id) values (1) returning id::text`).Scan(&active))
	require.NoError(t, pool.QueryRow(ctx, `insert into users (tg_user_id) values (2) returning id::text`).Scan(&other))
	_, err := pool.Exec(ctx, `insert into users (tg_user_id, deleted_at) values (3, now())`)
	require.NoError(t, err)
	ev := func(user any, bot, name, props, ago string) {
		_, err := pool.Exec(ctx,
			`insert into events (user_id, bot, name, props, created_at) values ($1::uuid, $2, $3, $4::jsonb, now() - $5::interval)`,
			user, bot, name, props, ago)
		require.NoError(t, err)
	}
	ev(active, "docs", "start", `{"new":true}`, "3 days")
	ev(active, "docs", "start", `{"new":false}`, "2 days") // a repeated /start is not a second new user
	ev(active, "docs", "search", `{}`, "2 days")
	ev(active, "docs", "search", `{}`, "2 days")
	ev(nil, "docs", "data_deleted", `{}`, "2 days")
	ev(nil, "docs", "start", `{"new":true}`, "2 days") // no user: not a new user
	ev(other, "other", "start", `{"new":true}`, "2 days")
	queries := metricQueries(t)

	for _, name := range []string{"sources_daily", "sources_weekly", "activation"} {
		t.Run(name, func(t *testing.T) {
			require.EqualValues(t, 1, sum(runMetric(t, pool, queries[name]), "new_users"))
		})
	}

	t.Run("nobody activated", func(t *testing.T) {
		require.Zero(t, sum(runMetric(t, pool, queries["activation"]), "activated_users"))
		require.Empty(t, runMetric(t, pool, queries["cloud_funnel"]))
	})

	t.Run("feature usage per active user", func(t *testing.T) {
		rows := runMetric(t, pool, queries["feature_usage"])
		require.EqualValues(t, 1, sum(rows, "search_users"))
		require.EqualValues(t, 2, sum(rows, "search_per_active"), "two searches by the one user who searched, who is one of the two active")
		require.Zero(t, sum(rows, "export_per_active"), "unused feature: zero, not null or an error")
	})

	t.Run("searches without a recorded outcome have no empty rate", func(t *testing.T) {
		rows := runMetric(t, pool, queries["search_results"])
		require.Len(t, rows, 1)
		requireRow(t, rows[0], "searches", 2, "recorded_searches", 0, "unrecorded_searches", 2, "empty_pct", nil)
	})
}
