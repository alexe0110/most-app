package converter

import (
	"bytes"
	"context"
	"fmt"
	"slices"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/fileop"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// albumLink leads from a stored PDF back to the photos it was made of. They are
// dropped only when the PDF is a saved document: until then they are all the user
// has in the bot. The link ends when the user chooses to save them one by one, and
// losing it is harmless: the photos wait on, and the purge takes them.
type albumLink struct {
	user   docsbot.UserID
	group  string
	photos []docsbot.DocumentID
	chatID int64
	msgID  int // the message of the choice, whose button saves the photos one by one
}

func (run albumRun) link() albumLink {
	photos := make([]docsbot.DocumentID, len(run.album.images))
	for i, img := range run.album.images {
		photos[i] = img.DocumentID
	}
	return albumLink{user: run.user, group: run.album.group, photos: photos, chatID: run.chatID, msgID: run.msgID}
}

// sendPDF uploads the PDF under its title and returns it as a file to store: the
// bytes stay with Telegram. After an error that is not a refusal (tg.IsRefusal) the
// PDF may still have arrived. Without an echo of the stored file FileID is "".
func (c *Converter) sendPDF(ctx context.Context, b *bot.Bot, chatID int64, title string, pdf fileop.Result) (docsbot.IncomingFile, error) {
	msg, err := b.SendDocument(ctx, &bot.SendDocumentParams{
		ChatID:   chatID,
		Document: &models.InputFileUpload{Filename: docsbot.RemoteName(title, "application/pdf", docsbot.KindDocument), Data: bytes.NewReader(pdf.Data)},
		Caption:  fmt.Sprintf(textResultPages, pdf.Pages, plural(pdf.Pages, pluralPageOne, pluralPageFew, pluralPageMany)),
	})
	if tg.IsRefusal(err) {
		return docsbot.IncomingFile{}, tg.APIError("sendDocument", err)
	}
	if err != nil { // the SDK quotes an answer it cannot decode, with the ids and the caption of the file
		return docsbot.IncomingFile{}, tg.PrivateAPIError("sendDocument", err)
	}
	if msg == nil || msg.Document == nil {
		return docsbot.IncomingFile{}, nil
	}
	return docsbot.IncomingFile{
		Kind: docsbot.KindDocument, FileID: msg.Document.FileID, FileUniqueID: msg.Document.FileUniqueID,
		Title: title, FileSize: msg.Document.FileSize, MIME: msg.Document.MimeType, PageCount: pdf.Pages,
	}, nil
}

// savePDF stores the delivered PDF as a new document and asks for its category. The
// photos stay; when the PDF could not be stored, so does the offer, for another try
// without a second file.
func (c *Converter) savePDF(ctx context.Context, b *bot.Bot, run albumRun) {
	if run.album.pdf.FileID == "" {
		c.show(ctx, b, run.chatID, run.msgID, textPDFForward, eachKeyboard(run.album.each))
		return
	}
	rep, err := c.svc.Receive(ctx, run.album.pdf)
	notSaved, choice := fmt.Sprintf(textPDFNotSaved, BtnAlbumPDF), choiceKeyboard(run.data.token, run.album.each)
	if err != nil {
		c.log.ErrorContext(ctx, "save album pdf", "err", err, "user_id", run.user)
		c.offerAgain(ctx, b, run, notSaved, c.reportable(choice, scenarioSave))
		return
	}
	switch r := rep.(type) {
	case docsbot.NeedCategory:
		c.offerPhotos(ctx, b, run, r.Doc.ID, textPDFReady)
		c.docs.SendNotice(ctx, b, run.chatID, rep)
	case docsbot.AlreadySaved: // the user has forwarded and saved it before another try
		c.offerPhotos(ctx, b, run, r.Doc.ID, textPDFSaved)
		c.docs.SendAlreadySaved(ctx, b, run.chatID, run.user, r.Doc.ID)
		c.PDFSaved(ctx, b, run.user, r.Doc.ID)
	default: // over a limit: the notice says which and what to do
		c.offerAgain(ctx, b, run, notSaved, choice)
		c.docs.SendNotice(ctx, b, run.chatID, rep)
	}
}

// offerPhotos shows text about the stored PDF on the message of the choice, which now
// offers only its photos one by one. They are linked to the PDF before the button is
// there, since its press ends the link.
func (c *Converter) offerPhotos(ctx context.Context, b *bot.Bot, run albumRun, pdf docsbot.DocumentID, text string) {
	c.links.Set(pdf, run.link())
	run.msgID = c.show(ctx, b, run.chatID, run.msgID, text, eachKeyboard(run.album.each))
	if _, ok := c.links.Take(pdf); ok { // not pressed yet; the message may be a new one
		c.links.Set(pdf, run.link())
	}
}

// KeepPhotos is called when the user chose to save the photos of an album one by one;
// photo is any of them. A PDF of theirs does not replace them any more.
func (c *Converter) KeepPhotos(user docsbot.UserID, photo docsbot.DocumentID) {
	c.links.DeleteFunc(func(_ docsbot.DocumentID, l albumLink) bool {
		return l.user == user && slices.Contains(l.photos, photo)
	})
}

// PDFSaved is called when the user has chosen a category for a document. If it is
// the PDF of an album, its photos that still wait for theirs are not needed any more.
func (c *Converter) PDFSaved(ctx context.Context, b *bot.Bot, user docsbot.UserID, id docsbot.DocumentID) {
	if link, ok := c.links.TakeIf(id, func(l albumLink) bool { return l.user == user }); ok {
		c.discardPhotos(ctx, b, link)
	}
}

// discardPhotos drops the photos of a saved PDF, those still waiting for a category.
// The message of the choice then has nothing left to offer. It is still that message:
// what turns it into their picker, and then their status, ends the link.
func (c *Converter) discardPhotos(ctx context.Context, b *bot.Bot, link albumLink) {
	n, err := c.svc.DiscardAlbum(ctx, link.user, link.group, link.photos)
	if err != nil {
		c.log.ErrorContext(ctx, "discard album", "err", err, "user_id", link.user)
		return
	}
	c.log.InfoContext(ctx, "album originals discarded", "user_id", link.user, "count", n)
	text := textPDFSaved
	if n > 0 {
		text += " " + textPhotosGone
	}
	c.out(b).Edit(ctx, link.chatID, link.msgID, text, tg.WithKeyboard(nil))
}
