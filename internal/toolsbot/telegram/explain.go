package telegram

import (
	"errors"
	"fmt"

	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/fileinfo"
	"github.com/alexe0110/most-app/internal/platform/fileop"
	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

// failureText says why the operation gave no file. What to do next follows it.
func failureText(t task, err error) string {
	many := len(t.draft.files) > 1
	var rate *admission.RateError
	switch {
	case errors.As(err, &rate):
		return fmt.Sprintf(textRate, waitText(rate.RetryAfter))
	case errors.Is(err, admission.ErrUserBusy):
		return textUserBusy
	case admission.Rejected(err):
		return textBusy
	case errors.Is(err, toolsbot.ErrNotSent):
		return textNotSent
	case errors.Is(err, toolsbot.ErrTimeout):
		return textTimeout
	case errors.Is(err, toolsbot.ErrFileTooLarge) && many:
		return fmt.Sprintf(textTooMuch, megabytes(fileop.MaxPhotosBytes))
	case errors.Is(err, toolsbot.ErrFileTooLarge):
		return fmt.Sprintf(textTooLarge, megabytes(tg.MaxFileBytes))
	case errors.Is(err, toolsbot.ErrDownload):
		return textDownloadFailed
	case errors.Is(err, toolsbot.ErrResultTooLarge):
		return textResultTooLarge
	}
	switch t.op {
	case toolsbot.OpPDFRotate, toolsbot.OpPDFPages, toolsbot.OpPDFMerge:
		return pdfFailure(many, err)
	case toolsbot.OpFileInfo, toolsbot.OpFileClean:
		return metadataFailure(err)
	}
	return imageFailure(t, err)
}

func imageFailure(t task, err error) string {
	switch many := len(t.draft.files) > 1; {
	case errors.Is(err, toolsbot.ErrUnsupported) && many:
		return textUnreadableOne
	case errors.Is(err, toolsbot.ErrUnsupported):
		return textUnreadable
	case errors.Is(err, toolsbot.ErrImageTooLarge):
		return fmt.Sprintf(textHugeImage, counted(convert.MaxPixels/1_000_000, unitMegapixelFew, unitMegapixelMany, unitMegapixelMany))
	case errors.Is(err, toolsbot.ErrNoGain):
		return fmt.Sprintf(textNoGain, megabytes(t.maxBytes))
	}
	return textFailed
}

func pdfFailure(many bool, err error) string {
	switch {
	case errors.Is(err, toolsbot.ErrUnreadable) && many:
		return textUnreadablePDFOne
	case errors.Is(err, toolsbot.ErrUnreadable):
		return textUnreadablePDF
	case errors.Is(err, toolsbot.ErrTooManyPages) && many:
		return fmt.Sprintf(textTooManyPagesAll, pageLimit(convert.MaxPDFPages))
	case errors.Is(err, toolsbot.ErrTooManyPages):
		return fmt.Sprintf(textTooManyPages, pageLimit(convert.MaxPDFPages))
	}
	return textFailed
}

func metadataFailure(err error) string {
	switch {
	case errors.Is(err, toolsbot.ErrUnsupported):
		return textUnsupportedInside
	case errors.Is(err, toolsbot.ErrUnreadable):
		return textUnreadableFile
	case errors.Is(err, toolsbot.ErrTooManyPages):
		return fmt.Sprintf(textTooManyPages, pageLimit(convert.MaxPDFPages))
	case errors.Is(err, toolsbot.ErrEncrypted):
		return textEncrypted
	case errors.Is(err, toolsbot.ErrNothingToClean):
		return textNothingToClean
	case errors.Is(err, toolsbot.ErrOwnerPassword):
		return textOwnerPassword
	case errors.Is(err, toolsbot.ErrSigned):
		return textSigned
	case errors.Is(err, toolsbot.ErrCleanFailed):
		return textCleanFailed
	case errors.Is(err, toolsbot.ErrStillDirty):
		return textStillDirty
	case errors.Is(err, toolsbot.ErrVerifyFailed):
		return textVerifyFailed
	}
	return textFailed
}

// caption goes under the result: what it is and how large it came out.
func caption(a action, res toolsbot.Result) string {
	size, was := humanSize(len(res.Data)), humanSize(res.InBytes)
	switch {
	case a.op == toolsbot.OpFileClean: // says what was checked, never that nothing is left
		return fmt.Sprintf(captionClean, size) + "\n" + fileinfo.CleanedSummary(res.Found.FileInfo, res.Left)
	case res.Pages > 0:
		return fmt.Sprintf(captionPDF, pages(res.Pages), size)
	case res.Missed:
		return fmt.Sprintf(captionMissed, megabytes(a.maxBytes), size, was)
	}
	return fmt.Sprintf(captionImage, size, was)
}
