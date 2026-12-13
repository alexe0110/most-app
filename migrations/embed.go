package migrations

import (
	"embed"
	"fmt"
	"io/fs"
)

// The embedded directories are package-level because go:embed only works on
// package variables; nothing writes to them.

//go:embed docsbot/*.sql
var docsbotFS embed.FS

//go:embed stickerbot/*.sql
var stickerbotFS embed.FS

// Set is one bot's migrations and the goose table that records them. Each bot
// applies only its own set, so deploying one bot never changes the other's schema.
type Set struct {
	FS    fs.FS
	Table string
}

// Docsbot is the migration set of Most Files. Its table keeps the goose default
// name: production already records versions 1..18 there.
func Docsbot() Set {
	return Set{FS: sub(docsbotFS, "docsbot"), Table: "goose_db_version"}
}

// Stickerbot is the migration set of Most Stickers. Its version table lives in
// public: goose creates it before the first migration creates schema stickers.
// The makefile's migrate target repeats the table name (make cannot import Go).
func Stickerbot() Set {
	return Set{FS: sub(stickerbotFS, "stickerbot"), Table: "goose_db_version_stickerbot"}
}

// All is every bot's set, for a database that holds them all, such as the test
// template.
func All() []Set { return []Set{Docsbot(), Stickerbot()} }

// sub roots fsys at dir, so goose sees the migration files at the top level.
func sub(fsys embed.FS, dir string) fs.FS {
	s, err := fs.Sub(fsys, dir)
	if err != nil {
		// fs.Sub fails only on an invalid path; dir is a constant embedded above.
		panic(fmt.Sprintf("migrations: sub %s: %v", dir, err))
	}
	return s
}
