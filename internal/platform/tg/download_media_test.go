package tg

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/admission"
)

// download is one call of a mediaFiles.
type download struct {
	fileID string
	limit  int
}

// mediaFiles serves files by id and records the calls. Like Bot it refuses a file
// over the limit; an unknown id hangs until ctx ends.
type mediaFiles struct {
	files map[string][]byte
	err   map[string]error
	calls []download
}

func (f *mediaFiles) DownloadLimited(ctx context.Context, fileID string, limit int) ([]byte, string, error) {
	f.calls = append(f.calls, download{fileID, limit})
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if err := f.err[fileID]; err != nil {
		return nil, "", err
	}
	data, ok := f.files[fileID]
	if !ok {
		<-ctx.Done()
		return nil, "", ctx.Err()
	}
	if len(data) > limit {
		return nil, "", ErrFileTooLarge
	}
	return data, "", nil
}

// oversized ignores the limit, as a broken downloader would.
type oversized struct{}

func (oversized) DownloadLimited(_ context.Context, _ string, limit int) ([]byte, string, error) {
	return make([]byte, limit+1), "", nil
}

// admitted returns the test's ctx holding a media slot, and the slot's release.
func admitted(t *testing.T) (context.Context, func()) {
	t.Helper()
	ctx, release, err := admission.New(admission.DefaultSlots, nil, nil).Acquire(t.Context(), "user", admission.Single)
	require.NoError(t, err)
	t.Cleanup(release)
	return ctx, release
}

func TestDownloadAdmitted(t *testing.T) {
	t.Parallel()
	errDown := errors.New("connection reset")
	held, _ := admitted(t)
	freed, release := admitted(t)
	release()
	cancelled, cancel := context.WithCancel(held)
	cancel()
	tests := []struct {
		name    string
		ctx     context.Context
		files   FileDownloader
		fileID  string
		limit   int
		want    string
		wantErr error
	}{
		{"exactly the limit", held, nil, "a", 3, "aaa", nil},
		{"over the limit", held, nil, "a", 2, "", ErrFileTooLarge},
		{"the downloader ignores the limit", held, oversized{}, "a", 2, "", ErrFileTooLarge},
		{"nothing left", held, nil, "a", 0, "", ErrFileTooLarge},
		{"less than nothing left", held, nil, "a", -1, "", ErrFileTooLarge},
		{"no slot", t.Context(), nil, "a", 3, "", admission.ErrBusy},
		{"slot already released", freed, nil, "a", 3, "", admission.ErrBusy},
		{"cancelled", cancelled, nil, "a", 3, "", context.Canceled},
		{"failed", held, nil, "down", 3, "", errDown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			files := tt.files
			if files == nil {
				files = &mediaFiles{files: map[string][]byte{"a": []byte("aaa")}, err: map[string]error{"down": errDown}}
			}

			data, err := DownloadAdmitted(tt.ctx, files, tt.fileID, tt.limit)

			require.ErrorIs(t, err, tt.wantErr)
			require.Equal(t, tt.want, string(data))
		})
	}
}

func TestDownloadAllAdmitted(t *testing.T) {
	t.Parallel()
	errDown := errors.New("connection reset")
	held, _ := admitted(t)
	cancelled, cancel := context.WithCancel(held)
	cancel()
	tests := []struct {
		name    string
		ctx     context.Context
		fileIDs []string
		total   int
		want    []string // the files returned, with an error too
		calls   []download
		wantErr error
	}{
		{"in order, each within what is left", held, []string{"c", "a", "bb"}, 10, []string{"ccccc", "a", "bb"},
			[]download{{"c", 10}, {"a", 5}, {"bb", 4}}, nil},
		{"exactly the total", held, []string{"a", "bb"}, 3, []string{"a", "bb"}, []download{{"a", 3}, {"bb", 2}}, nil},
		{"the same file twice", held, []string{"bb", "bb"}, 4, []string{"bb", "bb"}, []download{{"bb", 4}, {"bb", 2}}, nil},
		{"a later file overflows the total", held, []string{"a", "bb", "c", "a"}, 6, []string{"a", "bb"},
			[]download{{"a", 6}, {"bb", 5}, {"c", 3}}, ErrFileTooLarge},
		{"nothing is left for a later file", held, []string{"bb", "a", "a"}, 2, []string{"bb"}, []download{{"bb", 2}}, ErrFileTooLarge},
		{"the first file is too large", held, []string{"c", "a"}, 4, nil, []download{{"c", 4}}, ErrFileTooLarge},
		{"a download fails", held, []string{"a", "down", "bb"}, 10, []string{"a"}, []download{{"a", 10}, {"down", 9}}, errDown},
		{"no slot", t.Context(), []string{"a", "bb"}, 10, nil, nil, admission.ErrBusy},
		{"cancelled", cancelled, []string{"a", "bb"}, 10, nil, []download{{"a", 10}}, context.Canceled},
		{"no files", held, nil, 10, nil, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			files := &mediaFiles{
				files: map[string][]byte{"a": []byte("a"), "bb": []byte("bb"), "c": []byte("ccccc")},
				err:   map[string]error{"down": errDown},
			}

			fetched, err := DownloadAllAdmitted(tt.ctx, files, tt.fileIDs, tt.total)

			require.ErrorIs(t, err, tt.wantErr)
			require.Len(t, fetched, len(tt.want))
			for i, data := range fetched {
				require.Equal(t, tt.want[i], string(data))
			}
			require.Equal(t, tt.calls, files.calls)
		})
	}
}

// The deadline covers all the files, not each one, and ends only the downloads.
func TestDownloadAllAdmitted_sharesOneDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, _ := admitted(t)
		files := &mediaFiles{files: map[string][]byte{"a": []byte("a")}}
		start := time.Now()

		fetched, err := DownloadAllAdmitted(ctx, files, []string{"a", "stuck", "a"}, 10)

		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Equal(t, 80*time.Second, time.Since(start))
		require.Len(t, fetched, 1)
		require.Len(t, files.calls, 2, "nothing is fetched after the deadline")
		require.NoError(t, ctx.Err(), "the operation goes on")
	})
}
