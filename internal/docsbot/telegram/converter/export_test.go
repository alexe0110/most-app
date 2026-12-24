package converter

import (
	"context"

	"github.com/go-telegram/bot"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/fileop"
)

// Texts shared with the external tests: they assert on the same constants the bot
// renders, so a rewording does not break them.
const (
	BtnKeepClean                  = btnKeepClean
	BtnKeepOriginal               = btnKeepOriginal
	BtnReplaceCompressed          = btnReplaceCompressed
	BtnReplaceOriginal            = btnReplaceOriginal
	BtnSaveCompressed             = btnSaveCompressed
	BtnSaveJPG                    = btnSaveJPG
	BtnSavePDF                    = btnSavePDF
	BtnSkipResult                 = btnSkipResult
	PluralPageFew                 = pluralPageFew
	PluralPageMany                = pluralPageMany
	PluralPageOne                 = pluralPageOne
	TextCleanedKeep               = textCleanedKeep
	TextCompressNothing           = textCompressNothing
	TextConvertChooseLimit        = textConvertChooseLimit
	TextConvertDone               = textConvertDone
	TextConvertDownloadFailed     = textConvertDownloadFailed
	TextConvertFormatNotSupported = textConvertFormatNotSupported
	TextConvertPDFAccepted        = textConvertPDFAccepted
	TextConvertProgress           = textConvertProgress
	TextConvertResultOld          = textConvertResultOld
	TextGone                      = textGone
	TextInfoClean                 = textInfoClean
	TextInfoCompressedPhoto       = textInfoCompressedPhoto
	TextInfoEncrypted             = textInfoEncrypted
	TextInfoEncryptedOwner        = textInfoEncryptedOwner
	TextInfoSigned                = textInfoSigned
	TextInfoUnreadable            = textInfoUnreadable
	TextReplaceConfirm            = textReplaceConfirm
	TextResultPages               = textResultPages
	TextResultSwapped             = textResultSwapped
	TextStale                     = textStale
)

// SendPDF sends a made PDF the way every operation does, for results too large to
// make in a test.
func (c *Converter) SendPDF(ctx context.Context, b *bot.Bot, user int64, file fileop.Result) bool {
	return c.sendResult(ctx, b, user, user, resultFile{name: "result.pdf", file: file, kind: resultPDF})
}

// KeptResult is the file the save button with this token would store.
func (c *Converter) KeptResult(token string, user int64) (docsbot.IncomingFile, bool) {
	res, ok := c.results.peek(token, user)
	return res.file, ok
}
