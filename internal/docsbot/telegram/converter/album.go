package converter

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// AlbumImage is one image of an album offered as a PDF. MsgID keeps the page
// order because the updates can arrive out of order. DocumentID identifies the
// pending original to discard after the PDF is delivered.
type AlbumImage struct {
	MsgID      int
	FileID     string
	Size       int64
	DocumentID docsbot.DocumentID
}

// RegisterAlbum remembers an album's images for the "one PDF" button and returns
// the button's token.
func (c *Converter) RegisterAlbum(user docsbot.UserID, tgUser int64, group string, images []AlbumImage) string {
	sorted := slices.Clone(images)
	slices.SortFunc(sorted, func(a, b AlbumImage) int { return a.MsgID - b.MsgID })
	token := tg.NewToken()
	c.albums.put(token, tgUser, convAlbum{user: user, group: group, images: sorted})
	return token
}

// onAlbum merges the offered images into one PDF: conv:alb:<token>.
func (c *Converter) onAlbum(ctx context.Context, b *bot.Bot, p press) {
	chatID, token, tgUser := p.chatID, p.data.token(), p.tgUser
	if !p.hasUser {
		return
	}
	user := p.user
	album, ok := c.albums.peek(token, tgUser)
	if !ok || album.user != user {
		c.out(b).Send(ctx, chatID, textConvertResultOld)
		return
	}
	var declared int64
	for _, img := range album.images {
		if img.Size > maxAlbumBytes-declared {
			declared = maxAlbumBytes + 1
			break
		}
		declared += max(0, img.Size)
	}
	switch {
	case len(album.images) > maxAlbumPages:
		c.out(b).Send(ctx, chatID, fmt.Sprintf(textAlbumTooMany, maxAlbumPages)) // the buttons stay: save one by one
		return
	case declared > maxAlbumBytes:
		c.out(b).Send(ctx, chatID, fmt.Sprintf(textAlbumTooBig, maxAlbumBytes>>20))
		return
	}
	ctx, done, admitted := c.admit(ctx, b, chatID, tgUser, admission.Batch)
	if !admitted {
		return
	}
	defer done()
	album, ok = c.albums.take(token, tgUser) // a double tap stops here
	if !ok {
		return
	}

	// The choice message becomes the progress note; an error puts its buttons back.
	var choice *models.InlineKeyboardMarkup
	if p.msg != nil {
		choice = p.msg.ReplyMarkup
	}
	msgID := c.show(ctx, b, chatID, p.msgID, textConvertProgress, nil)
	pages := make([][]byte, 0, len(album.images))
	var total int
	dlCtx, cancel := context.WithTimeout(ctx, photosDownloadBudget)
	defer cancel()
	for _, img := range album.images {
		data, err := c.downloadLimited(dlCtx, img.FileID, maxAlbumBytes-total)
		if errors.Is(err, tg.ErrFileTooLarge) {
			c.albums.put(token, tgUser, album)
			c.show(ctx, b, chatID, msgID, fmt.Sprintf(textAlbumTooBig, maxAlbumBytes>>20), choice)
			return
		}
		if err != nil {
			c.log.ErrorContext(ctx, "convert download album image", "err", err, "user_id", user)
			c.albums.put(token, tgUser, album) // let the user retry
			c.show(ctx, b, chatID, msgID, textConvertDownloadFailed, choice)
			return
		}
		total += len(data)
		pages = append(pages, data)
	}
	ictx, cancelImage := context.WithTimeout(ctx, imageTimeout)
	pdf, err := convert.ImagesToPDF(ictx, pages)
	cancelImage()
	if err != nil {
		c.log.ErrorContext(ctx, "convert album to pdf", "err", err, "user_id", user, "pages", len(pages))
		c.albums.put(token, tgUser, album)
		c.show(ctx, b, chatID, msgID, convertErrorText(err), choice)
		return
	}
	c.log.InfoContext(ctx, "album converted", "user_id", user, "pages", len(pages), "in_bytes", total, "out_bytes", len(pdf))

	name := scanName(c.now())
	if !c.sendResult(ctx, b, chatID, tgUser, resultFile{name: name, data: pdf, kind: resultPDF}) {
		c.show(ctx, b, chatID, msgID, textSendFailed, c.reportable(textSendFailed, choice, scenarioAlbum))
		c.albums.put(token, tgUser, album)
		return
	}
	c.done(ctx, docsbot.ConvertAlbumPDF, docsbot.ConvertFromDocument)
	c.finish(ctx, b, chatID, msgID)
	c.discardAlbumOriginals(ctx, album)
}

func (c *Converter) discardAlbumOriginals(ctx context.Context, album convAlbum) {
	ids := make([]docsbot.DocumentID, 0, len(album.images))
	for _, img := range album.images {
		ids = append(ids, img.DocumentID)
	}
	n, err := c.svc.DiscardAlbum(ctx, album.user, album.group, ids)
	if err != nil {
		c.log.ErrorContext(ctx, "discard album", "err", err, "user_id", album.user)
		return
	}
	if n > 0 {
		c.log.InfoContext(ctx, "album originals discarded", "user_id", album.user, "count", n)
	}
}

// onSkip keeps only the file: conv:skip:<token>.
func (c *Converter) onSkip(ctx context.Context, b *bot.Bot, p press) {
	c.results.take(p.data.token(), p.tgUser)
	c.clearButtons(ctx, b, p)
}
