package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRenderSchemaMarksCardinalityAndKeys(t *testing.T) {
	s := newSchema()
	require.NoError(t, s.apply("fixture.sql", `-- +goose Up
create table users (id uuid primary key);
create table docs (id uuid primary key, user_id uuid not null references users (id), folder_id uuid references users (id));
create table profiles (user_id uuid primary key references users (id));
create table links (a uuid not null references users (id), b uuid not null, unique (a, b));
create table stickers.users (id uuid primary key);
create table stickers.packs (id uuid primary key, user_id uuid not null references stickers.users (id));`))
	out := renderSchema(s)

	tests := []struct {
		name string
		want string
	}{
		{name: "not null FK is one-to-many", want: `users ||--o{ docs : "user_id"`},
		{name: "nullable FK is zero-or-one parent", want: `users |o--o{ docs : "folder_id"`},
		{name: "FK that is the PK is one-to-one", want: `users ||--o| profiles : "user_id"`},
		{name: "FK in a composite unique stays one-to-many", want: `users ||--o{ links : "a"`},
		{name: "PK and FK diagram keys", want: "uuid user_id PK, FK\n"},
		{name: "FK and UK diagram keys", want: "uuid a FK, UK\n"},
		{name: "PK column is not null in the table", want: "| profiles | user_id | uuid | нет | PK, FK → users |"},
		{name: "nullable FK column", want: "| docs | folder_id | uuid | да | FK → users |"},
		{name: "composite unique listed", want: "- `links`: UNIQUE (a, b)"},
		{name: "schema-qualified diagram names", want: `stickers_users ||--o{ stickers_packs : "user_id"`},
		{name: "schema-qualified diagram entity", want: "    stickers_packs {\n"},
		{name: "schema-qualified names kept in the table", want: "| stickers.packs | user_id | uuid | нет | FK → stickers.users |"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Contains(t, out, tt.want)
		})
	}
}
