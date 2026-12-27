package converter

import (
	"context"
	"time"

	"github.com/go-telegram/bot"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/fileop"
)

// Texts shared with the external tests: they assert on the same constants the bot
// renders, so a rewording does not break them.
const (
	BtnSavePDF         = btnSavePDF
	BtnSkipResult      = btnSkipResult
	TextAlbumOld       = textAlbumOld
	TextDownloadFailed = textDownloadFailed
	TextResultOld      = textResultOld
	TextSendFailed     = textSendFailed
	TextSendUnsure     = textSendUnsure
)

// ScanName is the name of a PDF made on that day.
func ScanName(now time.Time) string { return scanName(now) }

// SendPDF sends a made PDF, for results too large to make in a test.
func (c *Converter) SendPDF(ctx context.Context, b *bot.Bot, user int64, file fileop.Result) error {
	return c.sendPDF(ctx, b, press{chatID: user, tgUser: user}, "result.pdf", file)
}

// KeptResult is the file the save button with this token would store.
func (c *Converter) KeptResult(token string, user int64) (docsbot.IncomingFile, bool) {
	res, ok := c.results.peek(token, user)
	return res.file, ok
}
