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
// pending original to discard once the PDF is saved.
type AlbumImage struct {
	MsgID      int
	FileID     string
	Size       int64
	DocumentID docsbot.DocumentID
}

// AlbumOffer is an album that can become one PDF.
type AlbumOffer struct {
	User    docsbot.UserID
	TgUser  int64 // the owner of the button
	Group   string
	Caption string // names the PDF; "" for none. Never logged.
	Images  []AlbumImage
	Each    string // data of the button that saves the photos one by one instead
}

// operationWait bounds the download, the making and the upload of a PDF. It ends
// before tg.HandlerTimeout, so the user can still be told what became of it.
const operationWait = tg.HandlerTimeout - 15*time.Second

// convAlbum is an album of images offered as one PDF.
type convAlbum struct {
	user    docsbot.UserID
	group   string
	caption string
	images  []AlbumImage // ordered by message id
	each    string
	// pdf is the PDF once it is in the chat, by the ids Telegram gave it: what is left
	// then is to store it, which needs no second file. Its FileID is "" until then.
	pdf docsbot.IncomingFile
}

// albumRun is a press of the "one PDF" button that got the album to work on.
type albumRun struct {
	press
	album convAlbum
	msgID int // the message of the choice: it shows the progress, then the outcome
}

// RegisterAlbum remembers an album for the "one PDF" button and returns the keyboard
// of the choice.
func (c *Converter) RegisterAlbum(o AlbumOffer) *models.InlineKeyboardMarkup {
	sorted := slices.Clone(o.Images)
	slices.SortFunc(sorted, func(a, b AlbumImage) int { return a.MsgID - b.MsgID })
	token := tg.NewToken()
	c.albums.put(token, o.TgUser, convAlbum{user: o.User, group: o.Group, caption: o.Caption, images: sorted, each: o.Each})
	return choiceKeyboard(token, o.Each)
}

// choiceKeyboard offers an album as one PDF or saved file by file; each is the data
// of the second button, which the docs adapter handles.
func choiceKeyboard(token, each string) *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{InlineKeyboard: append(
		[][]models.InlineKeyboardButton{{{Text: BtnAlbumPDF, CallbackData: AlbumCB(token)}}},
		eachKeyboard(each).InlineKeyboard...,
	)}
}

// eachKeyboard is what is left of the choice once the PDF is in the chat.
func eachKeyboard(each string) *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{{{Text: BtnAlbumEach, CallbackData: each}}}}
}

// onAlbum merges the offered images into one PDF, sends it and stores it as a new
// document: conv:alb:<token>. The photos stay as they are, see PDFSaved.
func (c *Converter) onAlbum(ctx context.Context, b *bot.Bot, p press) {
	if !p.hasUser {
		return
	}
	album, ok := c.albums.peek(p.data.token, p.tgUser)
	if !ok || album.user != p.user {
		c.out(b).Send(ctx, p.chatID, textAlbumOld) // the buttons stay: the other one needs no memory
		return
	}
	if album.pdf.FileID != "" {
		if album, ok = c.albums.take(p.data.token, p.tgUser); ok {
			c.savePDF(ctx, b, albumRun{press: p, album: album, msgID: p.msgID})
		}
		return
	}
	if album.tooBig() {
		c.out(b).Send(ctx, p.chatID, tooBigText()) // the buttons stay: save one by one
		return
	}
	// The key of the budget is the one cloud backups of the user take.
	ctx, release, err := c.media.Acquire(ctx, string(p.user), admission.Batch)
	if err != nil {
		c.out(b).Send(ctx, p.chatID, textMediaBusy)
		return
	}
	defer release()
	if album, ok = c.albums.take(p.data.token, p.tgUser); !ok { // a double tap stops here
		return
	}
	run := albumRun{press: p, album: album}
	run.msgID = c.show(ctx, b, p.chatID, p.msgID, textProgress, nil)
	if run.album.pdf, ok = c.deliver(ctx, b, run); ok {
		c.savePDF(ctx, b, run)
	}
}

// deliver makes the PDF and sends it. When that did not work out, it says so and
// reports false: the offer is back for another try.
func (c *Converter) deliver(ctx context.Context, b *bot.Bot, run albumRun) (docsbot.IncomingFile, bool) {
	work, cancel := context.WithTimeout(ctx, operationWait)
	defer cancel()
	choice := choiceKeyboard(run.data.token, run.album.each)
	pdf, problem := c.makePDF(work, run.album)
	if problem != "" {
		c.offerAgain(ctx, b, run, problem, choice)
		return docsbot.IncomingFile{}, false
	}
	file, err := c.sendPDF(work, b, run.chatID, c.svc.AlbumPDFTitle(run.album.caption), pdf)
	if err != nil {
		c.out(b).LogFailure(ctx, slog.LevelError, "send album pdf", err, "user_id", run.user)
		text := textSendFailed
		if !tg.IsRefusal(err) { // the PDF may be in the chat: only the user can tell
			text = fmt.Sprintf(textSendUnsure, BtnAlbumPDF)
		}
		c.offerAgain(ctx, b, run, text, c.reportable(choice, scenarioAlbum))
		return docsbot.IncomingFile{}, false
	}
	// Recorded once Telegram accepted the PDF, so a send that was refused or
	// left without an answer, which the user may repeat, is not counted.
	c.svc.Track(ctx, run.user, docsbot.EventConvertDone, docsbot.EventProps{Operation: docsbot.ConvertAlbumPDF, Entry: docsbot.ConvertFromDocument})
	file.UserID = run.user
	return file, true
}

// offerAgain puts the album back for another try and shows text and the keyboard on
// the message of the choice.
func (c *Converter) offerAgain(ctx context.Context, b *bot.Bot, run albumRun, text string, kb *models.InlineKeyboardMarkup) {
	c.albums.put(run.data.token, run.tgUser, run.album) // before its button is back
	c.show(ctx, b, run.chatID, run.msgID, text, kb)
}

// tooBig reports an album that does not fit into one PDF, as far as the declared
// sizes say. The number of photos needs no check: an album of Telegram has fewer than
// a PDF takes.
func (a convAlbum) tooBig() bool {
	total := int64(0)
	for _, img := range a.images {
		total += max(0, img.Size)
	}
	return total > fileop.MaxPhotosBytes
}

func tooBigText() string { return fmt.Sprintf(textAlbumTooBig, fileop.MaxPhotosBytes>>20) }

// makePDF downloads the photos and merges them; problem is what to tell the user
// when that did not work out.
func (c *Converter) makePDF(ctx context.Context, album convAlbum) (pdf fileop.Result, problem string) {
	fileIDs := make([]string, len(album.images))
	for i, img := range album.images {
		fileIDs[i] = img.FileID
	}
	photos, err := tg.DownloadAllAdmitted(ctx, c.files, fileIDs, fileop.MaxPhotosBytes)
	if errors.Is(err, tg.ErrFileTooLarge) {
		return fileop.Result{}, tooBigText()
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
