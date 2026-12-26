package converter

import (
	"bytes"
	"context"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/fileinfo"
)

// metadataFileName is "metadata-<name>.txt" for a document title.
func metadataFileName(title string) string {
	base := docsbot.DerivedTitle(title, "")
	if base == "" {
		base = nameFallbackDocument
	}
	return fileinfo.ListName(base)
}

// sendFileTimeout bounds the upload of the field list.
const sendFileTimeout = 30 * time.Second

// sendFieldList sends the whole list of fields as a text file. The list is a
// courtesy to the message above, so a failure is logged and nothing more.
func (c *Converter) sendFieldList(ctx context.Context, b *bot.Bot, chatID int64, title string, info convert.FileInfo) {
	ctx, cancel := context.WithTimeout(ctx, sendFileTimeout)
	defer cancel()
	_, err := b.SendDocument(ctx, &bot.SendDocumentParams{
		ChatID: chatID,
		Document: &models.InputFileUpload{
			Filename: metadataFileName(title),
			Data:     bytes.NewReader([]byte(fileinfo.Plain(title, info))),
		},
	})
	if err != nil {
		c.log.ErrorContext(ctx, "send field list", "err", err)
	}
}
