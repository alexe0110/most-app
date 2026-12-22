package converter

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// cleanedCopy is a cleaned file waiting for the choice between it and the
// original. The copy is already in Telegram: file holds the ids Telegram returned.
type cleanedCopy struct {
	user      docsbot.UserID
	sourceDoc docsbot.DocumentID
	file      docsbot.IncomingFile
}

// cleanRefusal says why a file is not cleaned, nil when it can be: without
// metadata the inspector knows there is nothing to remove, an encrypted PDF
// can't be rewritten, and a rewrite would break the signature of a signed one.
func cleanRefusal(info convert.FileInfo) error {
	switch {
	case info.NeedsPassword:
		return convert.ErrEncrypted
	case info.Clean():
		return errNothingToClean
	case info.Encrypted:
		return errOwnerPassword
	case info.Signed:
		return errSigned
	}
	return nil
}

// canClean reports whether the info screen offers «🧹 Очистить».
func canClean(info convert.FileInfo) bool { return cleanRefusal(info) == nil }

// withheldNote tells on the info screen why a file with metadata has no «🧹
// Очистить»; "" when it has one or the screen already says why.
func withheldNote(info convert.FileInfo) string {
	if err := cleanRefusal(info); errors.Is(err, errOwnerPassword) || errors.Is(err, errSigned) {
		return infoErrorText(err)
	}
	return ""
}

// onClean sends a copy of the document without its metadata: conv:cl:<docID>,
// pressed on the info screen, which becomes the progress message and is removed
// at the end. A copy is sent only once it passed the check; a refusal or a
// failure leaves the original as it is and offers no keep buttons.
func (c *Converter) onClean(ctx context.Context, b *bot.Bot, p press) {
	chatID, id := p.chatID, p.data.docID
	if id == "" || !p.hasUser {
		return
	}
	release, ok := c.claimMenu(chatID, p.msgID)
	if !ok {
		return
	}
	defer release()

	doc, ok := c.loadDoc(ctx, b, chatID, p.user, id)
	if !ok {
		return
	}
	if doc.Kind != docsbot.KindDocument || !Inspectable(doc) {
		c.out(b).Send(ctx, chatID, notInspectableText(doc))
		return
	}
	ctx, done, admitted := c.admit(ctx, b, chatID, p.tgUser, admission.Batch)
	if !admitted {
		return
	}
	defer done()
	msgID := c.showWorking(ctx, b, chatID, p.msgID)
	fail := func(what string, err error, attrs ...any) {
		c.logMetaFailure(ctx, what, err, append([]any{"user_id", p.user, "doc_id", id}, attrs...)...)
		c.show(ctx, b, chatID, msgID, infoErrorText(err), cleanErrorKeyboard(id, err))
	}

	data, before, err := c.loadInfo(ctx, doc)
	if err != nil {
		fail("inspect file", err)
		return
	}
	if err := cleanRefusal(before); err != nil {
		c.log.InfoContext(ctx, "file not cleaned", "user_id", p.user, "doc_id", id, "format", before.Type,
			"reason", metaFailure(err))
		c.show(ctx, b, chatID, msgID, infoErrorText(err), cleanErrorKeyboard(id, err))
		return
	}
	cleaned, after, err := cleanCopy(ctx, data, before)
	if err != nil {
		fail("clean file", err, "format", before.Type)
		return
	}

	name := resultFileName(doc.Title, nameFallbackDocument, nameTagClean, fileExt(before.Type))
	file := cleanedFile{name: name, caption: cleanedCaption(before, after), data: cleaned, pages: pdfPageCount(after), sourceDoc: id}
	if !c.sendCleaned(ctx, b, chatID, p.tgUser, file) {
		c.show(ctx, b, chatID, msgID, textSendFailed, c.reportable(textSendFailed, infoKeyboard(id, true), scenarioInfo))
		return
	}
	c.log.InfoContext(ctx, "file cleaned", "user_id", p.user, "doc_id", id, "format", before.Type,
		"in_bytes", len(data), "out_bytes", len(cleaned))
	c.track(ctx, docsbot.EventFileCleaned, before.Type)
	c.finish(ctx, b, chatID, msgID)
}

// cleanedFile is a cleaned copy ready to be sent.
type cleanedFile struct {
	name, caption string
	data          []byte
	pages         int // 0 when unknown or not a PDF
	sourceDoc     docsbot.DocumentID
}

// sendCleaned uploads the cleaned copy with the keep-which buttons and reports
// whether Telegram accepted it. As in sendResult the choice is remembered only if
// Telegram echoes the stored file back.
func (c *Converter) sendCleaned(ctx context.Context, b *bot.Bot, chatID, tgUser int64, f cleanedFile) bool {
	params := &bot.SendDocumentParams{
		ChatID:   chatID,
		Document: &models.InputFileUpload{Filename: f.name, Data: bytes.NewReader(f.data)},
		Caption:  f.caption,
	}
	user, haveUser := userID(ctx)
	token := tg.NewToken()
	if haveUser {
		params.ReplyMarkup = cleanedKeyboard(token)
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
	width, height := 0, 0
	if w, h, ok := convert.ImageSize(f.data); ok { // header only; other formats stay unknown
		width, height = w, h
	}
	c.cleaned.put(token, tgUser, cleanedCopy{
		user: user, sourceDoc: f.sourceDoc,
		file: docsbot.IncomingFile{
			Kind: docsbot.KindDocument, FileID: msg.Document.FileID, FileUniqueID: msg.Document.FileUniqueID,
			Title: docsbot.TrimExt(f.name), FileSize: msg.Document.FileSize, MIME: msg.Document.MimeType,
			PageCount: f.pages, Width: width, Height: height,
		},
	})
	return true
}

// onKeepClean makes the cleaned copy the document's file: conv:kc:<token>. The
// copy is taken first, so a double tap acts once; when the document cannot be
// changed right now it is put back and the buttons return.
func (c *Converter) onKeepClean(ctx context.Context, b *bot.Bot, p press) {
	chatID, token := p.chatID, p.data.token()
	cp, ok := c.cleaned.take(token, p.tgUser)
	if !ok {
		c.out(b).Send(ctx, chatID, textConvertResultOld)
		return
	}
	c.clearButtons(ctx, b, p)
	retry := func(text string) {
		c.cleaned.put(token, p.tgUser, cp)
		c.out(b).SetKeyboard(ctx, chatID, p.msgID, cleanedKeyboard(token))
		c.out(b).Send(ctx, chatID, text, tg.WithKeyboard(c.reportable(text, nil, scenarioInfo)))
	}

	rep, err := c.svc.ReplaceContent(ctx, cp.user, cp.sourceDoc, cp.file)
	if errors.Is(err, docsbot.ErrNotFound) {
		c.out(b).Send(ctx, chatID, textGone)
		return
	}
	if err != nil {
		c.log.ErrorContext(ctx, "keep cleaned copy", "err", err, "user_id", cp.user, "doc_id", cp.sourceDoc)
		retry(textError)
		return
	}
	switch r := rep.(type) {
	case docsbot.ReplaceBusy:
		retry(textReplaceBusy)
	case docsbot.ReplaceMissing:
		retry(fmt.Sprintf(textReplaceMissing, cloudLoc(r.Provider)))
	case docsbot.Replaced:
		c.showKept(ctx, b, chatID, cp.user, r.Doc, true)
	case docsbot.AlreadySaved:
		c.docs.SendAlreadySaved(ctx, b, chatID, cp.user, r.Doc.ID)
	default:
		c.docs.SendNotice(ctx, b, chatID, rep)
	}
}

// onKeepOriginal leaves the document as it is: conv:ko:<token>.
func (c *Converter) onKeepOriginal(ctx context.Context, b *bot.Bot, p press) {
	chatID := p.chatID
	cp, ok := c.cleaned.take(p.data.token(), p.tgUser)
	if !ok {
		c.out(b).Send(ctx, chatID, textConvertResultOld)
		return
	}
	c.clearButtons(ctx, b, p)
	doc, ok := c.loadDoc(ctx, b, chatID, cp.user, cp.sourceDoc)
	if !ok {
		return
	}
	c.showKept(ctx, b, chatID, cp.user, doc, false)
}

// showKept moves the user on after the choice: a document still waiting for its
// category gets the category picker, a saved one its card: the plain one when
// the user kept the original, it is no duplicate.
func (c *Converter) showKept(ctx context.Context, b *bot.Bot, chatID int64, user docsbot.UserID, doc docsbot.Document, replaced bool) {
	switch {
	case doc.Status == docsbot.StatusPending:
		c.docs.SendNotice(ctx, b, chatID, docsbot.NeedCategory{Doc: doc})
	case replaced:
		c.docs.SendReplaced(ctx, b, chatID, user, doc.ID)
	default:
		c.docs.SendCard(ctx, b, chatID, user, doc.ID)
	}
}

// fileExt is the extension of a file of the given type.
func fileExt(t convert.FileType) string {
	if t == convert.FileJPEG {
		return "jpg"
	}
	return string(t)
}
