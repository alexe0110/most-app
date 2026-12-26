package converter

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/fileinfo"
	"github.com/alexe0110/most-app/internal/platform/fileop"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// clearButtons removes the keyboard from the message a button was pressed on.
func (c *Converter) clearButtons(ctx context.Context, b *bot.Bot, p press) {
	if p.hasMsg {
		c.out(b).ClearKeyboard(ctx, p.chatID, p.msgID)
	}
}

// deleteCallbackMessage removes the message a button was pressed on.
func (c *Converter) deleteCallbackMessage(ctx context.Context, b *bot.Bot, p press) {
	if p.hasMsg {
		c.out(b).Delete(ctx, p.chatID, p.msgID)
	}
}

// resultKind is what a converted file is; it decides the labels of its buttons.
type resultKind int

const (
	resultPDF        resultKind = iota // any PDF: made from photos, or an edited one
	resultCompressed                   // a compressed image
	resultJPG                          // a WEBP converted to JPG
)

// saveText is the label of the button that stores the result as a document.
func (k resultKind) saveText() string {
	switch k {
	case resultCompressed:
		return btnSaveCompressed
	case resultJPG:
		return btnSaveJPG
	default:
		return btnSavePDF
	}
}

// replaceText is the label of the button that puts the result in place of the
// source document's file.
func (k resultKind) replaceText() string {
	if k == resultCompressed {
		return btnReplaceCompressed
	}
	return btnReplaceOriginal
}

// resultFile is a converted file ready to be sent.
type resultFile struct {
	name string
	file fileop.Result
	kind resultKind
	// sourceDoc is the stored document it was made from, "" when there is none.
	sourceDoc docsbot.DocumentID
	// caption is shown under the file; a PDF without one gets its page count.
	caption string
}

// sendResult uploads the converted file with the save (or replace) and
// do-nothing buttons and reports whether Telegram accepted it. The choice is
// remembered only if Telegram echoes the stored file back; if it doesn't, the
// buttons are removed again, since they could not work. Without the user's
// internal id the file goes out without buttons.
func (c *Converter) sendResult(ctx context.Context, b *bot.Bot, chatID, tgUser int64, r resultFile) bool {
	if n := r.file.Pages; n > 0 && r.caption == "" {
		r.caption = fmt.Sprintf(textResultPages, n, plural(n, pluralPageOne, pluralPageFew, pluralPageMany))
	}
	params := &bot.SendDocumentParams{
		ChatID:   chatID,
		Document: &models.InputFileUpload{Filename: r.name, Data: bytes.NewReader(r.file.Data)},
		Caption:  r.caption,
	}
	user, haveUser := userID(ctx)
	token := tg.NewToken()
	replace := false
	if haveUser {
		r.sourceDoc, replace = c.resultSource(ctx, user, r.sourceDoc)
		params.ReplyMarkup = resultKeyboard(token, r.kind, replace)
	}
	msg, err := b.SendDocument(ctx, params)
	if err != nil {
		c.log.ErrorContext(ctx, "send telegram document", "err", err)
		return false
	}
	if !haveUser {
		return true
	}
	if msg == nil || msg.Document == nil {
		c.removeKeyboard(ctx, b, chatID, msg)
		return true
	}
	c.results.put(token, tgUser, convResult{
		user: user, sourceDoc: r.sourceDoc, kind: r.kind, file: sentFile(msg.Document, r.name, r.file),
	})
	return true
}

// sentFile describes a sent result for saving it later: the ids of doc, the copy
// Telegram has stored, and what the operation knows about the file.
func sentFile(doc *models.Document, name string, r fileop.Result) docsbot.IncomingFile {
	return docsbot.IncomingFile{
		Kind: docsbot.KindDocument, FileID: doc.FileID, FileUniqueID: doc.FileUniqueID,
		Title: docsbot.TrimExt(name), FileSize: doc.FileSize, MIME: doc.MimeType,
		PageCount: r.Pages, Width: r.Width, Height: r.Height,
	}
}

// resultSource tells what the result may do to the document it was made from. A
// saved document can be replaced; a pending one (still waiting for its category)
// takes the result in place but is not "replaced"; one that is gone or cannot be
// read leaves no source, so nothing can be overwritten.
func (c *Converter) resultSource(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID) (src docsbot.DocumentID, saved bool) {
	if id == "" {
		return "", false
	}
	card, err := c.svc.Card(ctx, user, id)
	switch {
	case err == nil:
		return id, card.Doc.Status == docsbot.StatusSaved
	case errors.Is(err, docsbot.ErrNotFound):
		return "", false
	default:
		c.log.ErrorContext(ctx, "load result source", "err", err, "user_id", user, "doc_id", id)
		return "", false
	}
}

// compressedCaption says how much smaller the compressed image is.
func compressedCaption(before, after int) string {
	return fmt.Sprintf(textResultCompressed, fileinfo.HumanSize(int64(after)), fileinfo.HumanSize(int64(before)))
}

// done records a finished conversion. Call it once Telegram accepted the result,
// so a failed send, which the user retries, is not counted twice. The operation and
// the entry are fixed docsbot values, never anything the user typed.
func (c *Converter) done(ctx context.Context, op docsbot.ConvertOp, entry docsbot.ConvertEntry) {
	if user, ok := userID(ctx); ok {
		c.svc.Track(ctx, user, docsbot.EventConvertDone, docsbot.EventProps{Operation: op, Entry: entry})
	}
}

// entryOf tells where a conversion of source started: a stored document or, without
// one, a file sent to /convert. It is decided by where the session started, so a
// source deleted meanwhile does not change it.
func entryOf(source docsbot.DocumentID) docsbot.ConvertEntry {
	if source == "" {
		return docsbot.ConvertStandalone
	}
	return docsbot.ConvertFromDocument
}

// quickConvertOp maps a quick operation of a stored image to its event name.
func quickConvertOp(op string) docsbot.ConvertOp {
	switch op {
	case opPDF:
		return docsbot.ConvertPhotoPDF
	case opJPG:
		return docsbot.ConvertWebPJPG
	default:
		return docsbot.ConvertCompress
	}
}

// pdfConvertOp maps a PDF operation to its event name.
func pdfConvertOp(op string) docsbot.ConvertOp {
	switch op {
	case opRotate:
		return docsbot.ConvertPDFRotate
	case opKeep:
		return docsbot.ConvertPDFKeep
	case opDrop:
		return docsbot.ConvertPDFRemove
	default:
		return docsbot.ConvertPDFMerge
	}
}

// removeKeyboard strips the buttons from a sent message, when there is one.
func (c *Converter) removeKeyboard(ctx context.Context, b *bot.Bot, chatID int64, msg *models.Message) {
	if msg != nil {
		c.out(b).ClearKeyboard(ctx, chatID, msg.ID)
	}
}

// download fetches a Telegram file's bytes; the cap and the token-safe errors
// belong to the downloader.
func (c *Converter) download(ctx context.Context, fileID string) ([]byte, error) {
	return tg.DownloadAdmitted(ctx, c.files, fileID, tg.MaxFileBytes)
}

// resultFileName is the file name of a converted document: the title without its
// extension (fallback when there is none), a dash, the tag and the extension:
// "Договор-сжатый.jpg". Path separators are replaced so the name is a single path
// element.
func resultFileName(title, fallback, tag, ext string) string {
	base := docsbot.DerivedTitle(title, "") // drops the extension, trims the length
	if base == "" {
		base = fallback
	}
	base = strings.NewReplacer("/", "_", "\\", "_").Replace(base)
	return base + "-" + tag + "." + ext
}
