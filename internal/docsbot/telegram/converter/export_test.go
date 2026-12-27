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
	TextAlbumOld       = textAlbumOld
	TextDownloadFailed = textDownloadFailed
	TextPDFForward     = textPDFForward
	TextPDFNotSaved    = textPDFNotSaved
	TextPDFReady       = textPDFReady
	TextPDFSaved       = textPDFSaved
	TextPhotosGone     = textPhotosGone
	TextSendFailed     = textSendFailed
	TextSendUnsure     = textSendUnsure
)

// SendPDF sends a made PDF, for results too large to make in a test.
func (c *Converter) SendPDF(ctx context.Context, b *bot.Bot, chat int64, file fileop.Result) (docsbot.IncomingFile, error) {
	return c.sendPDF(ctx, b, chat, "result", file)
}
