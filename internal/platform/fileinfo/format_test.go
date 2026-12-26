package fileinfo

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestHumanSize(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		n    int64
		want string
	}{
		{"unknown", 0, ""},
		{"negative", -5, ""},
		{"one byte rounds up to a kilobyte", 1, "1 КБ"},
		{"exact kilobyte", 1024, "1 КБ"},
		{"just over a kilobyte", 1025, "2 КБ"},
		{"last kilobyte count", 1<<20 - 1024, "1023\u00A0КБ"},
		{"rounds up into megabytes", 1<<20 - 1, "1,0\u00A0МБ"},
		{"a megabyte", 1 << 20, "1,0 МБ"},
		{"megabytes with a decimal comma", 3*(1<<20) + 1<<19, "3,5 МБ"},
		{"huge", 1 << 40, "1048576,0 МБ"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, HumanSize(tt.n))
		})
	}
}
