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

// AlbumOffer is an album that can become one PDF. The docs adapter handles the buttons
// whose data it gives here.
type AlbumOffer struct {
	Token    string // names the offer in the data of buttons: a tg.NewToken
	User     docsbot.UserID
	TgUser   int64 // the owner of the buttons
	Group    string
	Caption  string // names the PDF; "" for none. Never logged.
	Images   []AlbumImage
	Question string // HTML of the message of the choice, to show it again
	Naming   string // data of the button that asks for the name of the PDF; "" for no button
	Each     string // data of the button that saves the photos one by one instead
}

// AlbumRef is an offered album and the message of its choice, on which the docs adapter
// asks for the name of the PDF.
type AlbumRef struct {
	Token  string
	User   docsbot.UserID
	TgUser int64
	ChatID int64
	MsgID  int
}

// operationWait bounds the download, the making and the upload of a PDF. It ends
// before tg.HandlerTimeout, so the user can still be told what became of it.
const operationWait = tg.HandlerTimeout - 15*time.Second

// convAlbum is an album of images offered as one PDF.
type convAlbum struct {
	user     docsbot.UserID
	group    string
	title    string       // of the PDF: the caption or the name the user gave; "" for none. Never logged.
	images   []AlbumImage // ordered by message id
	question string
	naming   string
	each     string
	// asked: the user was asked for the name on the message of the choice, and a name may
	// still come. What ends that: a name given, a refusal of the PDF it has begun, and any
	// build that gets the album, whatever comes of it, since the message is the build's then.
	// What does not: the "one PDF" button while it waits for a slot or when it is refused
	// one; «Отмена» or another action, after which the docs adapter has forgotten the prompt
	// and brings no text here.
	asked bool
	// pdf is the PDF once it is in the chat, by the ids Telegram gave it: what is left
	// then is to store it, which needs no second file. Its FileID is "" until then.
	pdf docsbot.IncomingFile
}

// delivered reports that the PDF is in the chat: its file has a name for good.
func (a convAlbum) delivered() bool { return a.pdf.FileID != "" }

// awaitsName reports that the next text of the user is the name of the PDF.
func (a convAlbum) awaitsName(user docsbot.UserID) bool {
	return a.asked && a.user == user && !a.delivered()
}

// albumRun is a press of the "one PDF" button, or a name given instead of it, that got
// the album to work on.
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
	album := convAlbum{
		user: o.User, group: o.Group, title: o.Caption, images: sorted,
		question: o.Question, naming: o.Naming, each: o.Each,
	}
	c.albums.put(o.Token, o.TgUser, album)
	return album.choiceKeyboard(o.Token)
}

// choiceKeyboard offers the album as one PDF, the same under a name the user gives, or
// saved file by file. A PDF in the chat can't be named any more.
func (a convAlbum) choiceKeyboard(token string) *models.InlineKeyboardMarkup {
	rows := [][]models.InlineKeyboardButton{{{Text: BtnAlbumPDF, CallbackData: AlbumCB(token)}}}
	if a.naming != "" && !a.delivered() {
		rows = append(rows, []models.InlineKeyboardButton{{Text: BtnAlbumName, CallbackData: a.naming}})
	}
	return &models.InlineKeyboardMarkup{InlineKeyboard: append(rows, eachKeyboard(a.each).InlineKeyboard...)}
}

// eachKeyboard is what is left of the choice once the PDF is in the chat.
func eachKeyboard(each string) *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{{{Text: BtnAlbumEach, CallbackData: each}}}}
}

// onAlbum makes the PDF of the offered album: conv:alb:<token>. When it can't, it says
// why in a message of its own and the buttons stay: saving one by one needs no memory.
func (c *Converter) onAlbum(ctx context.Context, b *bot.Bot, p press) {
	if !p.hasUser {
		return
	}
	refusal := TextAlbumOld
	if album, ok := c.albums.peek(p.data.token, p.tgUser); ok && album.user == p.user {
		refusal = c.build(ctx, b, p, album, false)
	}
	if refusal != "" {
		c.out(b).Send(ctx, p.chatID, refusal)
	}
}

// ProposedTitle is the title the PDF gets unless the user gives another, for the prompt
// that asks for it. From now on the album waits for the answer; it is remembered anew, so
// that it outlives the prompt. When there is nothing to name, refusal is what to tell the
// user instead.
func (c *Converter) ProposedTitle(ref AlbumRef) (title, refusal string) {
	album, ok := c.albums.update(ref.Token, ref.TgUser, func(a convAlbum) (convAlbum, bool) {
		a.asked = !a.tooBig()
		return a, a.user == ref.User && !a.delivered()
	})
	switch {
	case !ok:
		return "", TextAlbumOld
	case album.tooBig():
		return "", tooBigText()
	}
	return c.svc.AlbumPDFTitle(album.title), ""
}

// Choice is the message of the choice as it was sent, its text as HTML, to show it again
// after the prompt for the name. It reports false for an album that is not remembered.
func (c *Converter) Choice(ref AlbumRef) (question string, kb *models.InlineKeyboardMarkup, ok bool) {
	album, ok := c.albums.peek(ref.Token, ref.TgUser)
	if !ok || album.user != ref.User {
		return "", nil, false
	}
	return album.question, album.choiceKeyboard(ref.Token), true
}

// AwaitsName reports whether the album still waits for the name ProposedTitle has asked
// for. It does not once its button has started the PDF or the album is forgotten.
func (c *Converter) AwaitsName(ref AlbumRef) bool {
	album, ok := c.albums.peek(ref.Token, ref.TgUser)
	return ok && album.awaitsName(ref.User)
}

// BuildNamed makes the PDF of the album that waits for its name under the title the user
// gave, a docsbot.PDFTitle. The album keeps the title, so that the "one PDF" button
// repeats with it after a failure. The prompt gives way to the progress at once, and a
// refusal to the choice. An album that does not wait any more has lost to a press of that
// button, whose progress the message shows: like a double tap, it stops here in silence.
func (c *Converter) BuildNamed(ctx context.Context, b *bot.Bot, ref AlbumRef, title string) {
	album, ok := c.albums.update(ref.Token, ref.TgUser, func(a convAlbum) (convAlbum, bool) {
		awaits := a.awaitsName(ref.User)
		a.title, a.asked = title, false
		return a, awaits
	})
	if !ok {
		return
	}
	p := press{
		tgUser: ref.TgUser, user: ref.User, hasUser: true, chatID: ref.ChatID, msgID: ref.MsgID, hasMsg: true,
		data: callbackData{action: actAlbum, token: ref.Token},
	}
	// Nothing to press from here on: an «Отмена» would not stop what waits for a slot.
	p.msgID = c.show(ctx, b, ref.ChatID, ref.MsgID, textProgress, nil)
	refusal := c.build(ctx, b, p, album, true)
	if refusal == "" {
		return
	}
	// The refusal also takes the place of a prompt brought up meanwhile from an old copy of
	// the message. No album: the button's build has got it and shows its progress.
	album, ok = c.albums.update(ref.Token, ref.TgUser, func(a convAlbum) (convAlbum, bool) {
		a.asked = false
		return a, true
	})
	if ok {
		c.show(ctx, b, ref.ChatID, p.msgID, refusal, album.choiceKeyboard(ref.Token))
	}
}

// build merges the images of the album into one PDF, sends it and stores it as a new
// document; one that is in the chat already it only stores. The photos stay as they are,
// see PDFSaved. shown: the message has the progress already. It returns why it did not
// start, "" when it did or when another press has the album.
func (c *Converter) build(ctx context.Context, b *bot.Bot, p press, album convAlbum, shown bool) (refusal string) {
	if album.delivered() {
		if album, ok := c.albums.take(p.data.token, p.tgUser); ok {
			c.savePDF(ctx, b, albumRun{press: p, album: album, msgID: p.msgID})
		}
		return ""
	}
	if album.tooBig() {
		return tooBigText()
	}
	// The key of the budget is the one cloud backups of the user take.
	ctx, release, err := c.media.Acquire(ctx, string(p.user), admission.Batch)
	if err != nil {
		return textMediaBusy
	}
	defer release()
	album, ok := c.albums.take(p.data.token, p.tgUser)
	if !ok { // a double tap stops here
		return ""
	}
	album.asked = false // ends a prompt shown while this waited: the message is the build's now
	run := albumRun{press: p, album: album, msgID: p.msgID}
	if !shown {
		run.msgID = c.show(ctx, b, p.chatID, p.msgID, textProgress, nil)
	}
	if run.album.pdf, ok = c.deliver(ctx, b, run); ok {
		c.savePDF(ctx, b, run)
	}
	return ""
}

// deliver makes the PDF and sends it. When that did not work out, it says so and
// reports false: the offer is back for another try.
func (c *Converter) deliver(ctx context.Context, b *bot.Bot, run albumRun) (docsbot.IncomingFile, bool) {
	work, cancel := context.WithTimeout(ctx, operationWait)
	defer cancel()
	choice := run.album.choiceKeyboard(run.data.token)
	pdf, problem := c.makePDF(work, run.album)
	if problem != "" {
		c.offerAgain(ctx, b, run, problem, choice)
		return docsbot.IncomingFile{}, false
	}
	file, err := c.sendPDF(work, b, run.chatID, c.svc.AlbumPDFTitle(run.album.title), pdf)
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
