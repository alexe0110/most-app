package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const usersSQL = `-- +goose Up
create table users (
    id  uuid primary key default uuid_generate_v7(),
    tg  bigint not null, -- telegram id
    unique (tg)
);
`

func TestSchemaApplyBuildsTables(t *testing.T) {
	tests := []struct {
		name  string
		sql   string
		table string
		want  string // columns as "name type null keys" joined by "; "
		pk    []string
	}{
		{
			name:  "create table with columns and table keys",
			sql:   usersSQL,
			table: "users",
			want:  "id uuid false PK; tg bigint true UK",
			pk:    []string{"id"},
		},
		{
			name: "add column with references",
			sql: usersSQL + `create table docs (id uuid primary key);
alter table docs add column user_id uuid not null references users (id) on delete cascade,
    add column note text check (note <> '');`,
			table: "docs",
			want:  "id uuid false PK; user_id uuid true FK; note text false",
			pk:    []string{"id"},
		},
		{
			name: "rename column keeps keys",
			sql: usersSQL + `create table docs (id uuid, file text, unique (id, file));
alter table docs rename column file to remote_id;`,
			table: "docs",
			want:  "id uuid false UK; remote_id text false UK",
		},
		{
			name: "drop column removes its keys",
			sql: usersSQL + `create table docs (id uuid, file text, unique (id, file));
alter table docs drop column file;`,
			table: "docs",
			want:  "id uuid false",
		},
		{
			name: "primary key replacement",
			sql: usersSQL + `create table folders (user_id uuid not null, category text not null, primary key (user_id, category));
alter table folders add column provider text not null default 'google';
alter table folders drop constraint folders_pkey, add primary key (user_id, provider, category);`,
			table: "folders",
			want:  "user_id uuid true PK; category text true PK; provider text true PK",
			pk:    []string{"user_id", "provider", "category"},
		},
		{
			name: "statement blocks, indexes and checks are skipped",
			sql: `-- +goose Up
-- +goose StatementBegin
create function f() returns int language sql as $$ select 1; $$;
-- +goose StatementEnd
create table t (id uuid primary key);
create index t_idx on t (id);
alter table t add constraint t_check check (id is not null);
alter table t alter column id drop default;
alter table t drop constraint t_check;
-- +goose Down
alter table t add column gone text;`,
			table: "t",
			want:  "id uuid false PK",
			pk:    []string{"id"},
		},
		{
			name: "columns named like constraint keywords stay columns",
			sql: `-- +goose Up
create table t (id uuid primary key, check_at timestamptz, exclude_reason text, unique_id uuid, primary_flag boolean);`,
			table: "t",
			want:  "id uuid false PK; check_at timestamptz false; exclude_reason text false; unique_id uuid false; primary_flag boolean false",
			pk:    []string{"id"},
		},
		{
			name: "create if not exists with quoted default and block comment",
			sql: `-- +goose Up
create table if not exists t (
    id uuid primary key, /* a; b */
    note text default 'a;b, c' -- trailing; comment
);`,
			table: "t",
			want:  "id uuid false PK; note text false",
			pk:    []string{"id"},
		},
		{
			name: "drop column with if exists and cascade",
			sql: `-- +goose Up
create table t (id uuid primary key, a text, b text);
alter table t drop column if exists a cascade, drop column b restrict;`,
			table: "t",
			want:  "id uuid false PK",
			pk:    []string{"id"},
		},
		{
			name: "add column if not exists and add constraint unique",
			sql: `-- +goose Up
create table t (id uuid primary key, a text);
alter table t add column if not exists b text not null, add constraint t_a_b unique (a, b);`,
			table: "t",
			want:  "id uuid false PK; a text false UK; b text true UK",
			pk:    []string{"id"},
		},
		{
			name: "multi-action alter with check constraint",
			sql: `-- +goose Up
create table t (id uuid primary key);
alter table t add column n int, add constraint t_n_check check (n in (1, 2)), alter column n set default 1;`,
			table: "t",
			want:  "id uuid false PK; n int false",
			pk:    []string{"id"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newSchema()
			require.NoError(t, s.apply("fixture.sql", tt.sql))
			tbl, ok := s.tables[tt.table]
			require.True(t, ok)
			require.Equal(t, tt.want, describeColumns(tbl))
			require.Equal(t, tt.pk, tbl.PrimaryKey)
		})
	}
}

func TestSchemaApplyRejectsUnknownAlterAction(t *testing.T) {
	tests := []struct {
		name string
		sql  string
	}{
		{name: "rename table", sql: usersSQL + "alter table users rename to people;"},
		{name: "add without column keyword", sql: usersSQL + "alter table users add lang text;"},
		{name: "unknown table", sql: "-- +goose Up\nalter table ghosts add column x text;"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := newSchema().apply("0099_new.sql", tt.sql)
			require.Error(t, err)
			require.Contains(t, err.Error(), "0099_new.sql")
		})
	}
}

func TestLoadSchemaParsesRealMigrations(t *testing.T) {
	s, err := loadSchema("../../migrations")
	require.NoError(t, err)

	users, ok := s.tables["users"]
	require.True(t, ok)
	require.Equal(t, []string{"id"}, users.PrimaryKey)

	docs, ok := s.tables["documents"]
	require.True(t, ok)
	refs := map[string]string{}
	for _, c := range docs.Columns {
		refs[c.Name] = c.Ref
	}
	require.Equal(t, "users", refs["user_id"])
	require.Equal(t, "status_messages", refs["status_message_id"])
	require.Contains(t, refs, "remote_id")
	require.NotContains(t, refs, "drive_file_id")

	out := renderSchema(s)
	require.Contains(t, out, `users ||--o{ documents : "user_id"`)
	require.Contains(t, out, `status_messages |o--o{ documents : "status_message_id"`)
}

// describeColumns flattens a table for comparison: name, type, not null, keys.
func describeColumns(t *table) string {
	var cols []string
	for _, c := range t.Columns {
		col := fmt.Sprintf("%s %s %t %s", c.Name, c.Type, c.NotNull, strings.Join(t.keys(c), ", "))
		cols = append(cols, strings.TrimSpace(col))
	}
	return strings.Join(cols, "; ")
}
