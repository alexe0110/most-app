package converter

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// PDF operations of the menu (conv:q:<docID>:<op>).
const (
	opRotate = "rot"
	opKeep   = "keep"
	opDrop   = "drop"
	opMerge  = "merge"
)

// pdfTimeout bounds one PDF operation; a pathological file must not hold a worker.
const pdfTimeout = 20 * time.Second

// pdfSource is the PDF an operation works on: a stored document (docID set) or
// a file sent to /convert. Only the Telegram file id is kept; the bytes are
// downloaded when the operation runs.
type pdfSource struct {
	docID  docsbot.DocumentID
	title  string
	fileID string
}

// onPDFOp runs a PDF operation of the card menu on a stored document. The menu
// message is the progress note and then the session's dialogue message; on an
// error it shows the menu again.
func (c *Converter) onPDFOp(ctx context.Context, b *bot.Bot, p press, doc docsbot.Document, op string) {
	chatID := p.chatID
	menu := pdfMenuKeyboard(doc.ID)
	ctx, release, ok := c.admit(ctx, b, chatID, p.tgUser, admission.Single)
	if !ok {
		return
	}
	defer release()
	c.pdfOperation(ctx, b, chatID, p.tgUser, p.msgID, release,
		pdfSource{docID: doc.ID, title: doc.Title, fileID: doc.TgFileID}, op,
		func(msgID int, text string) {
			c.show(ctx, b, chatID, msgID, text, c.reportable(text, menu, scenarioPDF))
		})
}

// onSessionPDFOp runs an operation of the PDF menu of /convert (a PDF the user
// sent). The session is claimed for the run and goes back if the user can retry.
func (c *Converter) onSessionPDFOp(ctx context.Context, b *bot.Bot, p press, op string) {
	chatID, tgUser := p.chatID, p.tgUser
	initial, ok := c.sessions.check(tgUser, p.msgID, stepPDFMenu)
	if !ok {
		c.stale(ctx, b, p)
		return
	}
	ctx, release, ok := c.admit(ctx, b, chatID, tgUser, admission.Single)
	if !ok {
		return
	}
	defer release()
	sess, ok := c.sessions.claimGeneration(tgUser, p.msgID, initial.generation, stepPDFMenu)
	if !ok || len(sess.pdfs) == 0 {
		c.stale(ctx, b, p)
		return
	}
	c.pdfOperation(ctx, b, chatID, tgUser, sess.msgID, release,
		pdfSource{title: sess.sourceTitle, fileID: sess.pdfs[0].fileID}, op,
		func(msgID int, text string) {
			c.retry(ctx, b, chatID, tgUser, sess, msgID, text, c.reportable(text, pdfActionsKeyboard(), scenarioPDF))
		})
}

// pdfOperation runs a PDF operation on src. Rotating gives the result at once; the
// others open a session that collects the rest of the input (page range, more
// PDFs). The dialogue message msgID turns into the progress note; fail shows an
// error on it.
func (c *Converter) pdfOperation(ctx context.Context, b *bot.Bot, chatID, tgUser int64, msgID int, release func(), src pdfSource, op string, fail func(msgID int, text string)) {
	switch op {
	case opRotate, opKeep, opDrop, opMerge:
	default:
		return
	}
	user, _ := userID(ctx)
	msgID = c.show(ctx, b, chatID, msgID, textConvertProgress, nil)
	data, err := c.download(ctx, src.fileID)
	if err != nil {
		c.log.ErrorContext(ctx, "convert download document", "err", err, "user_id", user, "doc_id", src.docID)
		release()
		fail(msgID, textConvertDownloadFailed)
		return
	}

	pctx, cancel := context.WithTimeout(ctx, pdfTimeout)
	defer cancel()
	if op == opRotate {
		out, err := convert.RotatePDF(pctx, data, 90)
		if err != nil {
			c.log.ErrorContext(ctx, "convert pdf", "err", err, "user_id", user, "doc_id", src.docID, "op", op)
			release()
			fail(msgID, pdfErrorText(err))
			return
		}
		c.log.InfoContext(ctx, "pdf converted", "user_id", user, "doc_id", src.docID, "op", op, "in_bytes", len(data), "out_bytes", len(out))
		name := resultFileName(src.title, nameFallbackDocument, nameTagEdited, "pdf")
		if !c.sendResult(ctx, b, chatID, tgUser, resultFile{name: name, data: out, sourceDoc: src.docID, kind: resultPDF}) {
			release()
			fail(msgID, textSendFailed)
			return
		}
		c.done(ctx, pdfConvertOp(op), entryOf(src.docID))
		c.finish(ctx, b, chatID, msgID)
		return
	}

	// keep, drop and merge need more input: check the file now, then wait for it.
	pages, err := convert.PageCount(pctx, data)
	if err != nil {
		c.log.ErrorContext(ctx, "convert pdf", "err", err, "user_id", user, "doc_id", src.docID, "op", op)
		release()
		fail(msgID, pdfErrorText(err))
		return
	}
	c.log.InfoContext(ctx, "pdf session", "user_id", user, "doc_id", src.docID, "op", op, "pages", pages, "in_bytes", len(data))
	size := len(data)
	release()
	unlock := c.dialogue.lock(tgUser)
	// start replaces the user's own session and never refuses its owner, so the
	// old one is left alone until the new one exists.
	prev, hadPrev := c.sessions.live(tgUser)
	if src.docID == "" && hadPrev {
		unlock()
		fail(msgID, textStale)
		return
	}
	if !c.sessions.start(tgUser) {
		unlock()
		fail(msgID, textConvertBusy)
		return
	}
	if hadPrev {
		if prev.msgID != 0 {
			c.out(b).ClearKeyboard(ctx, chatID, prev.msgID)
		}
		c.out(b).Send(ctx, chatID, textPDFPrevCancelled)
	}
	next, prompt, kb := stepAwaitRange, textPDFKeepPrompt, cancelKeyboard()
	switch op {
	case opDrop:
		prompt = textPDFDropPrompt
	case opMerge:
		next, prompt, kb = stepMergePDF, textPDFMergePrompt, pdfKeyboard()
	}
	c.sessions.update(tgUser, func(s *session) {
		s.step, s.pdfOp = next, op
		s.sourceDoc, s.sourceTitle = src.docID, src.title
		s.pdfs, s.pdfBytes = []pdfPart{{fileID: src.fileID, size: size}}, size
	})
	c.sessions.setMsg(tgUser, c.show(ctx, b, chatID, msgID, prompt, kb))
	unlock()
}

// onPDFSource takes the PDF a user sends after «Действия с PDF» and offers the
// operations.
func (c *Converter) onPDFSource(ctx context.Context, b *bot.Bot, update *models.Update, generation uint64) {
	tgUser, _ := messageUser(update)
	chatID := update.Message.Chat.ID
	file := update.Message.Document
	if file.FileSize > convert.MaxInputBytes {
		c.out(b).Send(ctx, chatID, pdfTooLargeText())
		return
	}
	ctx, release, ok := c.admit(ctx, b, chatID, tgUser, admission.Single)
	if !ok {
		return
	}
	defer release()
	data, err := c.download(ctx, file.FileID)
	if err != nil {
		uid, _ := userID(ctx)
		c.log.ErrorContext(ctx, "convert download pdf", "err", err, "user_id", uid)
		c.out(b).Send(ctx, chatID, textConvertDownloadFailed)
		return
	}
	pctx, cancel := context.WithTimeout(ctx, pdfTimeout)
	defer cancel()
	if _, err := convert.PageCount(pctx, data); err != nil {
		c.out(b).Send(ctx, chatID, pdfErrorText(err))
		return
	}

	size := len(data)
	release()
	unlock := c.dialogue.lock(tgUser)
	defer unlock()
	advanced := false
	c.sessions.update(tgUser, func(s *session) {
		if s.generation != generation || s.step != stepAwaitPDF {
			return
		}
		advanced = true
		s.pdfs, s.pdfBytes = []pdfPart{{fileID: file.FileID, size: size}}, size
		s.sourceDoc, s.sourceTitle = "", file.FileName
		s.step = stepPDFMenu
	})
	if !advanced {
		return
	}
	c.moveDown(ctx, b, chatID, tgUser, textConvertPDFMenu, pdfActionsKeyboard())
}

// onRange applies the typed page range to the session's PDF. The session is
// claimed first, so two messages can't run the operation twice; it goes back
// when the user can try again.
func (c *Converter) onRange(ctx context.Context, b *bot.Bot, update *models.Update) {
	tgUser, _ := messageUser(update)
	chatID := update.Message.Chat.ID
	initial, ok := c.sessions.check(tgUser, 0, stepAwaitRange)
	if !ok {
		return
	}
	ctx, release, ok := c.admit(ctx, b, chatID, tgUser, admission.Single)
	if !ok {
		return
	}
	defer release()
	sess, ok := c.sessions.claimGeneration(tgUser, 0, initial.generation, stepAwaitRange)
	if !ok || len(sess.pdfs) == 0 {
		return
	}
	uid, _ := userID(ctx)
	msgID := c.show(ctx, b, chatID, sess.msgID, textConvertProgress, nil)
	// again puts the session back and asks once more at the bottom of the chat.
	again := func(text string) {
		unlock := c.dialogue.lock(tgUser)
		defer unlock()
		sess.msgID = msgID
		c.sessions.restore(tgUser, sess)
		c.moveDown(ctx, b, chatID, tgUser, text, c.reportable(text, cancelKeyboard(), scenarioPDF))
	}

	src, err := c.download(ctx, sess.pdfs[0].fileID)
	if err != nil {
		c.log.ErrorContext(ctx, "convert download pdf", "err", err, "user_id", uid, "doc_id", sess.sourceDoc)
		release()
		again(textConvertDownloadFailed)
		return
	}

	pctx, cancel := context.WithTimeout(ctx, pdfTimeout)
	defer cancel()
	out, err := convert.SelectPages(pctx, src, update.Message.Text, sess.pdfOp == opKeep)
	if errors.Is(err, convert.ErrBadPageRange) {
		release()
		again(textPDFBadRange)
		return
	}
	if err != nil {
		c.log.ErrorContext(ctx, "convert pdf", "err", err, "user_id", uid, "doc_id", sess.sourceDoc, "op", sess.pdfOp)
		c.show(ctx, b, chatID, msgID, pdfErrorText(err), nil)
		return
	}
	c.log.InfoContext(ctx, "pdf converted", "user_id", uid, "doc_id", sess.sourceDoc, "op", sess.pdfOp, "in_bytes", len(src), "out_bytes", len(out))
	name := resultFileName(sess.sourceTitle, nameFallbackDocument, nameTagEdited, "pdf")
	if !c.sendResult(ctx, b, chatID, tgUser, resultFile{name: name, data: out, sourceDoc: sess.sourceDoc, kind: resultPDF}) {
		release()
		again(textSendFailed)
		return
	}
	c.done(ctx, pdfConvertOp(sess.pdfOp), entryOf(sess.sourceDoc))
	c.finish(ctx, b, chatID, msgID)
}

// onPDFPart adds a PDF the user sent to a merge in progress.
func (c *Converter) onPDFPart(ctx context.Context, b *bot.Bot, update *models.Update) {
	tgUser, _ := messageUser(update)
	chatID := update.Message.Chat.ID
	sess, ok := c.sessions.live(tgUser)
	if !ok {
		return
	}
	if sess.step == stepAwaitPDF {
		c.onPDFSource(ctx, b, update, sess.generation)
		return
	}
	if sess.step == stepChooseAction || sess.step == stepPDFMenu {
		c.out(b).Send(ctx, chatID, textConvertTapButton)
		return
	}
	if sess.step != stepMergePDF {
		c.out(b).Send(ctx, chatID, textConvertUnsupported)
		return
	}
	file := update.Message.Document
	if len(sess.pdfs) >= convert.MaxPDFPages {
		c.out(b).Send(ctx, chatID, fmt.Sprintf(textPDFTooMany, convert.MaxPDFPages))
		return
	}
	if file.FileSize > int64(convert.MaxInputBytes-sess.pdfBytes) {
		c.out(b).Send(ctx, chatID, pdfTooLargeText())
		return
	}
	// Download once to check the file; only its id and size are kept.
	ctx, release, ok := c.admit(ctx, b, chatID, tgUser, admission.Single)
	if !ok {
		return
	}
	defer release()
	data, err := c.downloadLimited(ctx, file.FileID, convert.MaxInputBytes-sess.pdfBytes)
	if errors.Is(err, tg.ErrFileTooLarge) {
		c.out(b).Send(ctx, chatID, pdfTooLargeText())
		return
	}
	if err != nil {
		uid, _ := userID(ctx)
		c.log.ErrorContext(ctx, "convert download pdf", "err", err, "user_id", uid)
		c.out(b).Send(ctx, chatID, textConvertDownloadFailed)
		return
	}
	pctx, cancel := context.WithTimeout(ctx, pdfTimeout)
	defer cancel()
	if _, err := convert.PageCount(pctx, data); err != nil {
		c.out(b).Send(ctx, chatID, pdfErrorText(err))
		return
	}

	size := len(data)
	release()
	unlock := c.dialogue.lock(tgUser)
	defer unlock()
	total, tooLarge, tooMany := 0, false, false
	c.sessions.update(tgUser, func(s *session) {
		if s.generation != sess.generation || s.step != stepMergePDF {
			return
		}
		if len(s.pdfs) >= convert.MaxPDFPages {
			tooMany = true
			return
		}
		if s.pdfBytes+size > convert.MaxInputBytes {
			tooLarge = true
			return
		}
		s.pdfs = append(s.pdfs, pdfPart{fileID: file.FileID, size: size})
		s.pdfBytes += size
		total = len(s.pdfs)
	})
	if tooMany {
		c.out(b).Send(ctx, chatID, fmt.Sprintf(textPDFTooMany, convert.MaxPDFPages))
		return
	}
	if tooLarge {
		c.out(b).Send(ctx, chatID, pdfTooLargeText())
		return
	}
	if total == 0 {
		return
	}
	c.moveDown(ctx, b, chatID, tgUser, fmt.Sprintf(textPDFMergeAdded, total, plural(total, pluralFileOne, pluralFileFew, pluralFileMany)), pdfKeyboard())
}

// finishMerge joins the collected PDFs. The session is claimed first, so a
// double «Готово» runs the merge once.
func (c *Converter) finishMerge(ctx context.Context, b *bot.Bot, p press) {
	tgUser, chatID := p.tgUser, p.chatID
	if _, ok := c.sessions.check(tgUser, p.msgID, stepMergePDF); !ok {
		c.stale(ctx, b, p)
		return
	}
	r := c.reserveMedia(ctx, b, chatID, tgUser, admission.Batch)
	if r == nil {
		return
	}
	defer r.Cancel()
	unlock := c.dialogue.lock(tgUser) // see finishPDF
	msgID := p.msgID
	sess, ok := c.sessions.check(tgUser, msgID, stepMergePDF)
	if !ok {
		unlock()
		c.stale(ctx, b, p)
		return
	}
	if len(sess.pdfs) < 2 {
		unlock()
		c.out(b).Send(ctx, chatID, textPDFMergeNeeded)
		return
	}
	ctx, release, err := r.Acquire(ctx)
	if err != nil {
		unlock()
		c.out(b).Send(ctx, chatID, textMediaBusy)
		return
	}
	defer release()
	sess, ok = c.sessions.claimGeneration(tgUser, msgID, sess.generation, stepMergePDF)
	if !ok {
		unlock()
		release()
		c.stale(ctx, b, p)
		return
	}
	uid, _ := userID(ctx)
	msgID = c.show(ctx, b, chatID, msgID, textConvertProgress, nil)
	unlock()

	files := make([][]byte, 0, len(sess.pdfs))
	total := 0
	dlCtx, cancelDownload := context.WithTimeout(ctx, photosDownloadBudget)
	defer cancelDownload()
	for _, part := range sess.pdfs {
		data, err := c.downloadLimited(dlCtx, part.fileID, convert.MaxInputBytes-total)
		if errors.Is(err, tg.ErrFileTooLarge) {
			c.show(ctx, b, chatID, msgID, pdfTooLargeText(), nil)
			return
		}
		if err != nil {
			c.log.ErrorContext(ctx, "convert download pdf", "err", err, "user_id", uid, "doc_id", sess.sourceDoc)
			release()
			c.retry(ctx, b, chatID, tgUser, sess, msgID, textConvertDownloadFailed, pdfKeyboard())
			return
		}
		total += len(data)
		files = append(files, data)
	}

	pctx, cancel := context.WithTimeout(ctx, pdfTimeout)
	defer cancel()
	out, err := convert.MergePDF(pctx, files)
	if err != nil {
		c.log.ErrorContext(ctx, "convert pdf", "err", err, "user_id", uid, "doc_id", sess.sourceDoc, "op", opMerge, "files", len(files))
		c.show(ctx, b, chatID, msgID, pdfErrorText(err), nil)
		return
	}
	c.log.InfoContext(ctx, "pdf converted", "user_id", uid, "doc_id", sess.sourceDoc, "op", opMerge, "files", len(files), "out_bytes", len(out))
	name := resultFileName(sess.sourceTitle, nameFallbackDocument, nameTagEdited, "pdf")
	if !c.sendResult(ctx, b, chatID, tgUser, resultFile{name: name, data: out, sourceDoc: sess.sourceDoc, kind: resultPDF}) {
		release()
		c.retry(ctx, b, chatID, tgUser, sess, msgID, textSendFailed, c.reportable(textSendFailed, pdfKeyboard(), scenarioPDF))
		return
	}
	c.done(ctx, docsbot.ConvertPDFMerge, entryOf(sess.sourceDoc))
	c.finish(ctx, b, chatID, msgID)
}

func pdfTooLargeText() string { return fmt.Sprintf(textPDFTooLarge, convert.MaxInputBytes>>20) }

// pdfErrorText maps a PDF error to a user message.
func pdfErrorText(err error) string {
	switch {
	case errors.Is(err, convert.ErrOutputTooLarge):
		return textMediaOutputTooLarge
	case errors.Is(err, convert.ErrPDFTooLarge):
		return pdfTooLargeText()
	case errors.Is(err, convert.ErrPDFTooManyPages):
		return fmt.Sprintf(textPDFTooMany, convert.MaxPDFPages)
	case errors.Is(err, convert.ErrTimeout):
		return textPDFTimeout
	case errors.Is(err, convert.ErrBadPageRange):
		return textPDFBadRange
	default:
		return textPDFInvalid
	}
}

// pdfMenuKeyboard is the menu of a PDF document.
func pdfMenuKeyboard(id docsbot.DocumentID) *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{
		{
			{Text: btnPDFRotate, CallbackData: quickCB(id, opRotate)},
			{Text: btnPDFMerge, CallbackData: quickCB(id, opMerge)},
		},
		{{Text: btnPDFKeep, CallbackData: quickCB(id, opKeep)}},
		{{Text: btnPDFDrop, CallbackData: quickCB(id, opDrop)}},
		{{Text: btnQuickCancel, CallbackData: cbMenuCancel}},
	}}
}

// pdfActionsKeyboard is the PDF menu of /convert: the operations are bound to
// the session, not to a stored document.
func pdfActionsKeyboard() *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{
		{
			{Text: btnPDFRotate, CallbackData: cbSessRotate},
			{Text: btnPDFMerge, CallbackData: cbSessMerge},
		},
		{{Text: btnPDFKeep, CallbackData: cbSessKeep}},
		{{Text: btnPDFDrop, CallbackData: cbSessDrop}},
		{{Text: btnCancel, CallbackData: cbCancel}},
	}}
}
