package converter

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/go-telegram/bot"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// MIME types of the Office files the info screen reads.
const (
	mimeDOCX = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	mimeXLSX = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	mimePPTX = "application/vnd.openxmlformats-officedocument.presentationml.presentation"
)

// Inspectable reports whether the «О файле» screen has something to say about
// the document: a photo (it was compressed by Telegram) or a file of a supported
// type within the download limit. The real type is found from the bytes later;
// this only decides whether to offer the button.
func Inspectable(doc docsbot.Document) bool {
	switch doc.Kind {
	case docsbot.KindPhoto:
		return true
	case docsbot.KindDocument:
		return (doc.FileSize == 0 || doc.FileSize <= tg.MaxFileBytes) && inspectableType(doc.MIME, doc.Title)
	}
	return false
}

// inspectableType judges by the declared MIME type or, when it is missing or
// generic, by the file extension.
func inspectableType(mime, name string) bool {
	switch mime {
	case "image/jpeg", "image/jpg", mimePNG, "image/webp", "image/heic", "image/heif", mimePDF, mimeDOCX, mimeXLSX, mimePPTX:
		return true
	case "", "application/octet-stream":
		switch strings.ToLower(filepath.Ext(name)) {
		case ".jpg", ".jpeg", ".png", ".webp", ".heic", ".heif", ".pdf", ".docx", ".xlsx", ".pptx":
			return true
		}
	}
	return false
}

// notInspectableText explains why the screen has nothing to show for a document
// that was offered the button earlier: it may have been over the limit already,
// the check being about the stored size.
func notInspectableText(doc docsbot.Document) string {
	if doc.Kind == docsbot.KindDocument && doc.FileSize > tg.MaxFileBytes {
		return infoTooLargeText()
	}
	return textInfoUnsupported
}

// showWorking turns the pressed message into the progress note and takes its
// buttons away, so nothing can be pressed while the work runs. If the edit fails
// the note goes out as a new message.
func (c *Converter) showWorking(ctx context.Context, b *bot.Bot, chatID int64, msgID int) int {
	if err := c.out(b).TryEdit(ctx, chatID, msgID, textConvertProgress, tg.WithKeyboard(nil)); err == nil {
		return msgID
	}
	return c.show(ctx, b, chatID, msgID, textConvertProgress, nil)
}

// metaTimeout bounds one metadata operation (reading, cleaning, checking the
// copy: each gets its own). A PDF takes no longer than an image here: pdfTimeout
// and imageTimeout are the same 20 seconds, so one value serves both.
const metaTimeout = imageTimeout

// onInfo shows what is hidden in a stored document: conv:i:<docID>. The message
// it was pressed on (the picker) stays as it is.
func (c *Converter) onInfo(ctx context.Context, b *bot.Bot, p press) {
	chatID, id := p.chatID, p.data.docID
	if id == "" || !p.hasUser {
		return
	}
	release, ok := c.claimMenu(chatID, p.msgID)
	if !ok {
		return // a double tap: the running one answers
	}
	defer release()

	doc, ok := c.loadDoc(ctx, b, chatID, p.user, id)
	if !ok {
		return
	}
	out, back := c.out(b), infoKeyboard(id, false)
	switch {
	case doc.Kind == docsbot.KindPhoto:
		out.Send(ctx, chatID, textInfoCompressedPhoto, tg.WithKeyboard(back))
		return
	case !Inspectable(doc):
		out.Send(ctx, chatID, notInspectableText(doc), tg.WithKeyboard(back))
		return
	}
	ctx, done, admitted := c.admit(ctx, b, chatID, p.tgUser, admission.Single)
	if !admitted {
		return
	}
	defer done()
	_, info, err := c.loadInfo(ctx, doc)
	if err != nil {
		c.logMetaFailure(ctx, "inspect file", err, "user_id", p.user, "doc_id", id)
		out.Send(ctx, chatID, infoErrorText(err), tg.WithKeyboard(back))
		return
	}
	c.log.InfoContext(ctx, "file inspected", "user_id", p.user, "doc_id", id, "format", info.Type,
		"bytes", info.Size, "clean", info.Clean(), "fields", info.FieldCount())
	text, cut := renderInfo(doc.Title, info)
	shown := out.Send(ctx, chatID, text,
		tg.WithHTML(), tg.WithoutPreview(), tg.WithKeyboard(infoKeyboard(id, canClean(info))))
	if shown == 0 {
		return
	}
	c.track(ctx, docsbot.EventFileInfo, info.Type)
	if cut {
		c.sendFieldList(ctx, b, chatID, doc.Title, info)
	}
}

// track records a file_info or file_cleaned event. The format is the only prop:
// no metadata value or file name ever reaches an event.
func (c *Converter) track(ctx context.Context, name docsbot.EventName, t convert.FileType) {
	if user, ok := userID(ctx); ok {
		c.svc.Track(ctx, user, name, docsbot.EventProps{Format: fileFormat(t)})
	}
}

// fileFormat maps a detected file type to its event value.
func fileFormat(t convert.FileType) docsbot.FileFormat {
	switch t {
	case convert.FileJPEG:
		return docsbot.FormatJPEG
	case convert.FilePNG:
		return docsbot.FormatPNG
	case convert.FileWebP:
		return docsbot.FormatWebP
	case convert.FileHEIC:
		return docsbot.FormatHEIC
	case convert.FilePDF:
		return docsbot.FormatPDF
	case convert.FileDOCX:
		return docsbot.FormatDOCX
	case convert.FileXLSX:
		return docsbot.FormatXLSX
	case convert.FilePPTX:
		return docsbot.FormatPPTX
	}
	return ""
}

// loadInfo downloads the document and reads its metadata, under metaTimeout.
func (c *Converter) loadInfo(ctx context.Context, doc docsbot.Document) ([]byte, convert.FileInfo, error) {
	data, err := c.download(ctx, doc.TgFileID)
	if err != nil {
		return nil, convert.FileInfo{}, fmt.Errorf("%w: %w", errDownload, err)
	}
	ictx, cancel := context.WithTimeout(ctx, metaTimeout)
	defer cancel()
	info, err := convert.Inspect(ictx, data)
	if err != nil {
		return nil, convert.FileInfo{}, err
	}
	return data, info, nil
}
