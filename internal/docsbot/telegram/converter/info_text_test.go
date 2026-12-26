package converter

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMetadataFileName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		title string
		want  string
	}{
		{"Скан/паспорта.png", "metadata-Скан_паспорта.txt"},
		{`a\b.pdf`, "metadata-a_b.txt"},
		{"", "metadata-документ.txt"},
	}
	for _, tt := range tests {
		t.Run(tt.title, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tt.want, metadataFileName(tt.title))
		})
	}
}
