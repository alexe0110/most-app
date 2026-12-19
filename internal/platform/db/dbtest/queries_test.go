package dbtest_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/db/dbtest"
)

func TestNamedQueries(t *testing.T) {
	tests := []struct {
		name string
		text string
		want map[string]string
	}{
		{"no blocks", "-- header only\nselect 1;\n", map[string]string{}},
		{
			"header is not a query, blocks end at the next name",
			"-- header\n\n-- name: first\n-- about it\nselect 1;\n\n-- name: second\nselect 2;\n",
			map[string]string{"first": "-- about it\nselect 1;", "second": "select 2;"},
		},
		{
			"a name must be the whole line",
			"-- name: real\nselect 1;\n-- name: not a name\nselect 2;\n",
			map[string]string{"real": "select 1;\n-- name: not a name\nselect 2;"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, dbtest.NamedQueries(tt.text))
		})
	}
}
