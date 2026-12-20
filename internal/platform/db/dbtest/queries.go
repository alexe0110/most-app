package dbtest

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// queryName marks the start of a block in an operator query file. It is
// compiled once and never changed.
var queryName = regexp.MustCompile(`(?m)^-- name: (\w+)\s*$`)

// NamedQueries splits a file of `-- name: <name>` blocks (docs/metrics*.sql)
// into its queries by name; a block runs up to the next name line. The
// operator runs such a file whole with psql, tests run it block by block.
func NamedQueries(text string) map[string]string {
	marks := queryName.FindAllStringSubmatchIndex(text, -1)
	out := make(map[string]string, len(marks))
	for i, m := range marks {
		end := len(text)
		if i+1 < len(marks) {
			end = marks[i+1][0]
		}
		out[text[m[2]:m[3]]] = strings.TrimSpace(text[m[1]:end])
	}
	return out
}

// QueryJSON runs a query, which may end with ";", and returns its rows as JSON
// objects: numeric columns compare as plain numbers and SQL null is nil.
func QueryJSON(ctx context.Context, pool *pgxpool.Pool, query string) ([]map[string]any, error) {
	query = strings.TrimSuffix(strings.TrimSpace(query), ";")
	// The line breaks keep a leading or trailing "--" comment from swallowing the wrapper.
	rows, err := pool.Query(ctx, "select to_jsonb(q) from (\n"+query+"\n) q")
	if err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, fmt.Errorf("scan row: %w", err)
		}
		var row map[string]any
		if err := json.Unmarshal(raw, &row); err != nil {
			return nil, fmt.Errorf("decode row: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read rows: %w", err)
	}
	return out, nil
}
