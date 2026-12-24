package fileop

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/convert"
)

// fixture reads a test file of platform/convert.
func fixture(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("../convert/testdata/" + name)
	require.NoError(t, err)
	return data
}

func TestOperations_cancelledContextIsATimeout(t *testing.T) {
	t.Parallel()
	photo, pdf := testJPEG(t, 64, 48), testPDF(t, 100, 110)
	before := inspectFixture(t, "gps.jpg")
	tests := []struct {
		name string
		run  func(ctx context.Context) error
	}{
		{"photos to pdf", func(ctx context.Context) error { _, err := PhotosToPDF(ctx, [][]byte{photo}); return err }},
		{"compress", func(ctx context.Context) error { _, err := Compress(ctx, photo, 100, convert.JPEG); return err }},
		{"to jpg", func(ctx context.Context) error { _, err := ToJPG(ctx, photo); return err }},
		{"rotate", func(ctx context.Context) error { _, err := Rotate(ctx, pdf, 90); return err }},
		{"select pages", func(ctx context.Context) error { _, err := SelectPages(ctx, pdf, "1", true); return err }},
		{"merge", func(ctx context.Context) error { _, err := Merge(ctx, [][]byte{pdf, pdf}); return err }},
		{"page count", func(ctx context.Context) error { _, err := PageCount(ctx, pdf); return err }},
		{"inspect", func(ctx context.Context) error { _, err := Inspect(ctx, photo); return err }},
		{"clean", func(ctx context.Context) error { _, _, err := Clean(ctx, fixture(t, "gps.jpg"), before); return err }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.NoError(t, tt.run(t.Context()), "the input itself is fine")
			ctx, cancel := context.WithCancel(t.Context())
			cancel()

			require.ErrorIs(t, tt.run(ctx), convert.ErrTimeout)
		})
	}
}
