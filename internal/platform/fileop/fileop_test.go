package fileop

import (
	"context"
	"os"
	"sync/atomic"
	"testing"
	"time"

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

// timeoutSpy counts the timeouts set on it: context.WithTimeout has to ask its
// parent for the deadline, and nothing past that sees the parent.
type timeoutSpy struct {
	context.Context
	set atomic.Int32
}

func (s *timeoutSpy) Deadline() (time.Time, bool) {
	s.set.Add(1)
	return s.Context.Deadline()
}

// Every engine call runs under a timeout of its own, and a context that ends
// first is reported as one too.
func TestOperations_timeouts(t *testing.T) {
	t.Parallel()
	photo, pdf := testJPEG(t, 64, 48), testPDF(t, 100, 110)
	before := inspectFixture(t, "gps.jpg")
	tests := []struct {
		name  string
		calls int32 // to the engine
		run   func(ctx context.Context) error
	}{
		{"photos to pdf", 1, func(ctx context.Context) error { _, err := PhotosToPDF(ctx, [][]byte{photo}); return err }},
		{"compress", 1, func(ctx context.Context) error { _, err := Compress(ctx, photo, 100, convert.JPEG); return err }},
		{"to jpg", 1, func(ctx context.Context) error { _, err := ToJPG(ctx, photo); return err }},
		{"rotate and count", 2, func(ctx context.Context) error { _, err := Rotate(ctx, pdf, 90); return err }},
		{"select pages and count", 2, func(ctx context.Context) error { _, err := SelectPages(ctx, pdf, "1", true); return err }},
		{"merge and count", 2, func(ctx context.Context) error { _, err := Merge(ctx, [][]byte{pdf, pdf}); return err }},
		{"page count", 1, func(ctx context.Context) error { _, err := PageCount(ctx, pdf); return err }},
		// A PDF: for an image the engine asks for the deadline itself.
		{"inspect", 1, func(ctx context.Context) error { _, err := Inspect(ctx, pdf); return err }},
		{"clean and check", 2, func(ctx context.Context) error { _, _, err := Clean(ctx, fixture(t, "gps.jpg"), before); return err }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			spy := &timeoutSpy{Context: t.Context()}
			require.NoError(t, tt.run(spy), "the input itself is fine")
			require.Equal(t, tt.calls, spy.set.Load())

			ctx, cancel := context.WithCancel(t.Context())
			cancel()

			require.ErrorIs(t, tt.run(ctx), convert.ErrTimeout)
		})
	}
}
