package telegram

import (
	"errors"
	"fmt"
	"html"

	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/emoji"
	"github.com/alexe0110/most-app/internal/platform/fileinfo"
	"github.com/alexe0110/most-app/internal/platform/fileop"
	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

// notDoneText is the screen of an operation that gave no file: why and what to do next.
func notDoneText(reason, after string) string {
	return fmt.Sprintf(textNotDone, emoji.Warn.Tag(), reason, after)
}

// unsureText is the screen of a result that may have arrived. whatToDo is partUnsure*.
func unsureText(whatToDo string) string {
	return fmt.Sprintf(textUnsure, emoji.Warn.Tag(), whatToDo)
}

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
		return fmt.Sprintf(textNoGain, targetSize(t.maxBytes))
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
	case errors.Is(err, toolsbot.ErrRestricted):
		return textRestrictedPDFOne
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

// caption (HTML) goes under the result: what it is and how large it came out.
func caption(a action, res toolsbot.Result) string {
	size, was := humanSize(len(res.Data)), fmt.Sprintf(partWas, humanSize(res.InBytes))
	count := ""
	if res.Pages > 0 {
		count = shortPages(res.Pages)
	}
	switch a.op {
	case toolsbot.OpFileClean: // says what was checked, never that nothing is left
		summary := html.EscapeString(fileinfo.CleanedSummary(res.Found.FileInfo, res.Left))
		return fmt.Sprintf(captionClean, facts(fileinfo.TypeName(res.Found.Type), count, size), summary)
	case toolsbot.OpCompress, toolsbot.OpWebPJPG:
		known := facts(fileinfo.TypeName(madeType(a.format)), size, was)
		if res.Missed {
			return fmt.Sprintf(captionMissed, known, targetSize(a.maxBytes))
		}
		return fmt.Sprintf(captionDone, known)
	}
	done := fmt.Sprintf(captionDone, facts(nameTypePDF, count, size))
	if res.SignatureLost {
		done += captionSigned
	}
	return done
}
