package docsbottest

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// The fake's similarity gives pg_trgm's values, so the fake ranks fuzzy
// matches like Postgres does.
func TestSimilarity_matchesPgTrgm(t *testing.T) {
	tests := []struct {
		a, b string
		want float64
	}{
		{"word", "WORD", 1},
		{"Паспорт", "паспрот", 4.0 / 12},
		{"Пасспорт", "паспорт", 7.0 / 10},
		{"1000 рублей", "100%", 4.0 / 12},
		{"Паспорт РК", "паспрот", 4.0 / 15},
		{"", "паспорт", 0},
		{"%", "%", 0},
	}
	for _, tt := range tests {
		t.Run(tt.a+"/"+tt.b, func(t *testing.T) {
			require.InDelta(t, tt.want, similarity(tt.a, tt.b), 1e-9)
		})
	}
}
