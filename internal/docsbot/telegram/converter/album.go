package converter

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/fileop"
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

// operationWait bounds the download, the making and the upload of a PDF. It ends
// before tg.HandlerTimeout, so the user can still be told what became of it.
const operationWait = tg.HandlerTimeout - 15*time.Second

// convAlbum is an album of images offered as one PDF.
type convAlbum struct {
	user   docsbot.UserID
	group  string
	images []AlbumImage // ordered by message id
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
	chatID, token, tgUser := p.chatID, p.data.token, p.tgUser
	if !p.hasUser {
		return
	}
	user := p.user
	album, ok := c.albums.peek(token, tgUser)
	if !ok || album.user != user {
		c.out(b).Send(ctx, chatID, textAlbumOld) // the buttons stay: the other one needs no memory
		return
	}
	if refusal := album.refusal(); refusal != "" {
		c.out(b).Send(ctx, chatID, refusal) // the buttons stay: save one by one
		return
	}
	// The key of the budget is the one cloud backups of the user take.
	ctx, release, err := c.media.Acquire(ctx, string(user), admission.Batch)
	if err != nil {
		c.out(b).Send(ctx, chatID, textMediaBusy)
		return
	}
	defer release()
	album, ok = c.albums.take(token, tgUser) // a double tap stops here
	if !ok {
		return
	}

	// The choice message becomes the progress note; an error puts its buttons back.
	var choice *models.InlineKeyboardMarkup
	if p.msg != nil {
		choice = p.msg.ReplyMarkup
	}
	msgID := c.show(ctx, b, chatID, p.msgID, textProgress, nil)
	work, cancel := context.WithTimeout(ctx, operationWait)
	defer cancel()
	pdf, problem := c.makePDF(work, album)
	if problem != "" {
		c.albums.put(token, tgUser, album) // let the user retry
		c.show(ctx, b, chatID, msgID, problem, choice)
		return
	}
	if err := c.sendPDF(work, b, p, scanName(c.now()), pdf); err != nil {
		c.out(b).LogFailure(ctx, slog.LevelError, "send album pdf", err, "user_id", user)
		text := textSendFailed
		if !tg.IsRefusal(err) { // the PDF may be in the chat: only the user can tell
			text = fmt.Sprintf(textSendUnsure, BtnAlbumPDF)
		}
		c.albums.put(token, tgUser, album) // before its button is back
		c.show(ctx, b, chatID, msgID, text, c.reportable(choice, scenarioAlbum))
		return
	}
	// Recorded once Telegram accepted the PDF, so a send that was refused or
	// left without an answer, which the user may repeat, is not counted.
	c.svc.Track(ctx, user, docsbot.EventConvertDone, docsbot.EventProps{Operation: docsbot.ConvertAlbumPDF, Entry: docsbot.ConvertFromDocument})
	c.finish(ctx, b, chatID, msgID)
	c.discardAlbumOriginals(ctx, album)
}

// refusal tells why the album does not fit into one PDF, "" when it does as far as
// the declared sizes say.
func (a convAlbum) refusal() string {
	if len(a.images) > fileop.MaxPhotos {
		return fmt.Sprintf(textAlbumTooMany, fileop.MaxPhotos)
	}
	left := int64(fileop.MaxPhotosBytes)
	for _, img := range a.images {
		if img.Size > left {
			return fmt.Sprintf(textAlbumTooBig, fileop.MaxPhotosBytes>>20)
		}
		left -= max(0, img.Size)
	}
	return ""
}

// makePDF downloads the photos and merges them; problem is what to tell the user
// when that did not work out.
func (c *Converter) makePDF(ctx context.Context, album convAlbum) (pdf fileop.Result, problem string) {
	fileIDs := make([]string, len(album.images))
	for i, img := range album.images {
		fileIDs[i] = img.FileID
	}
	photos, err := tg.DownloadAllAdmitted(ctx, c.files, fileIDs, fileop.MaxPhotosBytes)
	if errors.Is(err, tg.ErrFileTooLarge) {
		return fileop.Result{}, fmt.Sprintf(textAlbumTooBig, fileop.MaxPhotosBytes>>20)
	}
	if err != nil {
		c.log.ErrorContext(ctx, "convert download album image", "err", err, "user_id", album.user)
		return fileop.Result{}, textDownloadFailed
	}
	pdf, err = fileop.PhotosToPDF(ctx, photos)
	if err != nil {
		c.log.ErrorContext(ctx, "convert album to pdf", "err", err, "user_id", album.user, "pages", len(photos))
		return fileop.Result{}, albumErrorText(err)
	}
	total := 0
	for _, photo := range photos {
		total += len(photo)
	}
	c.log.InfoContext(ctx, "album converted", "user_id", album.user, "pages", pdf.Pages, "in_bytes", total, "out_bytes", len(pdf.Data))
	return pdf, ""
}

// discardAlbumOriginals removes the photos that are pages of the delivered PDF, those
// still waiting for a category.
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

// scanName is the file name of a PDF made on that day.
func scanName(now time.Time) string { return fmt.Sprintf(nameScan, now.Format("02.01.2006")) }

// albumErrorText tells the user why the PDF was not made.
func albumErrorText(err error) string {
	switch {
	case errors.Is(err, convert.ErrOutputTooLarge):
		return textOutputTooLarge
	case errors.Is(err, convert.ErrImageTooLarge):
		return textImageTooLarge
	case errors.Is(err, convert.ErrUnsupportedFormat):
		return textUnsupported
	default:
		return textConvertFailed
	}
}
