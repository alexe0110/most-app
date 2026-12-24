package converter

import (
	"context"
	"errors"
	"fmt"

	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/fileop"
)

// errDownload marks a failure to fetch the file, as opposed to reading it.
var errDownload = errors.New("download file")

// infoTooLargeText is the refusal for a file over the input limit.
func infoTooLargeText() string { return fmt.Sprintf(textInfoTooLarge, convert.MaxInputBytes>>20) }

// logMetaFailure logs a failed metadata operation once. The error text of a
// parser can quote bytes of the user's file, so only its class is logged; a
// download failure is token-safe and logged whole.
func (c *Converter) logMetaFailure(ctx context.Context, what string, err error, attrs ...any) {
	if errors.Is(err, errDownload) {
		c.log.ErrorContext(ctx, what+": download failed", append(attrs, "err", err)...)
		return
	}
	c.log.WarnContext(ctx, what+" failed", append(attrs, "reason", metaFailure(err))...)
}

// metaFailure names why a metadata operation failed or was refused. Here and in
// infoErrorText the fileop errors go before the convert ones they can wrap.
func metaFailure(err error) string {
	switch {
	case errors.Is(err, fileop.ErrNothingToClean):
		return "nothing_to_clean"
	case errors.Is(err, fileop.ErrOwnerPassword):
		return "encrypted"
	case errors.Is(err, fileop.ErrSigned):
		return "signed"
	case errors.Is(err, fileop.ErrCleanFailed):
		return "clean_failed"
	case errors.Is(err, fileop.ErrStillDirty):
		return "still_dirty"
	case errors.Is(err, fileop.ErrVerifyFailed):
		return "verify_failed"
	case errors.Is(err, convert.ErrUnsupportedFormat):
		return "unsupported"
	case errors.Is(err, convert.ErrFileTooLarge):
		return "too_large"
	case errors.Is(err, convert.ErrPDFTooManyPages):
		return "too_many_pages"
	case errors.Is(err, convert.ErrEncrypted):
		return "encrypted"
	case errors.Is(err, convert.ErrTimeout):
		return "timeout"
	case errors.Is(err, convert.ErrUnreadable):
		return "unreadable"
	}
	return "other"
}

// infoErrorText is what the user is told about a failed or refused metadata
// operation.
func infoErrorText(err error) string {
	// Before fileop.ErrCleanFailed that wraps it: a smaller file is the way out.
	if errors.Is(err, convert.ErrOutputTooLarge) {
		return textMediaOutputTooLarge
	}
	switch {
	case errors.Is(err, errDownload):
		return textConvertDownloadFailed
	case errors.Is(err, fileop.ErrNothingToClean):
		return textInfoClean
	case errors.Is(err, fileop.ErrOwnerPassword):
		return textInfoEncryptedOwner
	case errors.Is(err, fileop.ErrSigned):
		return textInfoSigned
	case errors.Is(err, fileop.ErrCleanFailed):
		return textInfoCleanFailed
	case errors.Is(err, fileop.ErrStillDirty):
		return textInfoStillDirty
	case errors.Is(err, fileop.ErrVerifyFailed):
		return textInfoVerifyFailed
	case errors.Is(err, convert.ErrUnsupportedFormat):
		return textInfoUnsupported
	case errors.Is(err, convert.ErrFileTooLarge):
		return infoTooLargeText()
	case errors.Is(err, convert.ErrPDFTooManyPages):
		return fmt.Sprintf(textPDFTooMany, convert.MaxPDFPages)
	case errors.Is(err, convert.ErrEncrypted):
		return textInfoEncrypted
	case errors.Is(err, convert.ErrTimeout):
		return textPDFTimeout
	default:
		return textInfoUnreadable
	}
}

// cleanErrorKeyboard is the keyboard under a failed or refused cleaning: «🧹
// Очистить» again only when another try can end differently (a timeout, a
// failed download), else just «← Назад».
func cleanErrorKeyboard(id docsbot.DocumentID, err error) *models.InlineKeyboardMarkup {
	retry := errors.Is(err, convert.ErrTimeout) || errors.Is(err, errDownload)
	return infoKeyboard(id, retry)
}
