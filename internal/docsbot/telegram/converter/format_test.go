package converter

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPlural(t *testing.T) {
	t.Parallel()
	tests := []struct {
		n    int
		page string
	}{
		{0, "страниц"},
		{1, "страница"},
		{2, "страницы"},
		{4, "страницы"},
		{5, "страниц"},
		{11, "страниц"},
		{12, "страниц"},
		{14, "страниц"},
		{21, "страница"},
		{22, "страницы"},
		{25, "страниц"},
		{101, "страница"},
		{111, "страниц"},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.n), func(t *testing.T) {
			require.Equal(t, tt.page, plural(tt.n, pluralPageOne, pluralPageFew, pluralPageMany))
		})
	}
}
