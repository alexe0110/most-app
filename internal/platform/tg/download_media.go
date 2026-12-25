package tg

import (
	"context"
	"time"

	"github.com/alexe0110/most-app/internal/platform/admission"
)

// allDownloadsWait caps the downloads of one operation together. It is well under
// HandlerTimeout, so a failure can still be shown to the user on a live ctx.
const allDownloadsWait = 80 * time.Second

// FileDownloader fetches a Telegram file's bytes and content type by file_id,
// refusing a file over limit bytes with ErrFileTooLarge. Bot implements it.
type FileDownloader interface {
	DownloadLimited(ctx context.Context, fileID string, limit int) (data []byte, mime string, err error)
}

// DownloadAdmitted fetches one file of at most limit bytes for an operation that
// holds a media slot in ctx; without one it is admission.ErrBusy, so no bytes are
// loaded past the process budget. A file over the limit is ErrFileTooLarge.
func DownloadAdmitted(ctx context.Context, files FileDownloader, fileID string, limit int) ([]byte, error) {
	if !admission.Held(ctx) {
		return nil, admission.ErrBusy
	}
	if limit <= 0 {
		return nil, ErrFileTooLarge
	}
	data, _, err := files.DownloadLimited(ctx, fileID, limit)
	if len(data) > limit {
		return nil, ErrFileTooLarge
	}
	if err != nil {
		return nil, err
	}
	return data, nil
}

// DownloadAllAdmitted is DownloadAdmitted for several files, in order, under one
// deadline and a shared limit of total bytes: each file may take what the ones
// before it left. It stops at the first failure and returns the files fetched so
// far with the error, so the caller can tell a first file that is too large from
// a total that is.
func DownloadAllAdmitted(ctx context.Context, files FileDownloader, fileIDs []string, total int) ([][]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, allDownloadsWait)
	defer cancel()
	fetched := make([][]byte, 0, len(fileIDs))
	for _, id := range fileIDs {
		data, err := DownloadAdmitted(ctx, files, id, total)
		if err != nil {
			return fetched, err
		}
		total -= len(data)
		fetched = append(fetched, data)
	}
	return fetched, nil
}
