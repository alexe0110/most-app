package telegram

import (
	"context"
	"errors"
	"fmt"

	"github.com/alexe0110/most-app/internal/platform/fileop"
	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

// Files is the toolsbot.Files port over the Bot API download.
type Files struct{ D tg.FileDownloader }

var _ toolsbot.Files = Files{}

// Download fetches the files in order, all together within the limit of one PDF,
// which for a single file is the limit of the Bot API.
func (f Files) Download(ctx context.Context, fileIDs []string) ([][]byte, error) {
	files, err := tg.DownloadAllAdmitted(ctx, f.D, fileIDs, fileop.MaxPhotosBytes)
	switch {
	case errors.Is(err, tg.ErrFileTooLarge):
		return files, fmt.Errorf("download: %w", toolsbot.ErrFileTooLarge)
	case err != nil:
		return files, fmt.Errorf("%w: %w", toolsbot.ErrDownload, err)
	}
	return files, nil
}
