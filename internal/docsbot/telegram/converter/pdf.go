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

// pdfTimeout bounds one PDF operation; a pathological file must not hold a worker.
const pdfTimeout = 20 * time.Second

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
	pages, err := convert.PageCount(pctx, data)
	if err != nil {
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
		s.pdfs, s.pdfBytes = []pdfPart{{fileID: file.FileID, size: size, pages: pages}}, size
		s.sourceDoc, s.sourceTitle = "", file.FileName
		s.step = stepPDFMenu
	})
	if !advanced {
		return
	}
	c.moveDown(ctx, b, chatID, tgUser, textConvertPDFMenu, pdfActionsKeyboard())
}

// onRange applies the typed page range to the session's PDF. The session is
// claimed first, so two messages can't run the operation twice. The claim and the
// progress note are one change of the dialogue: a refusal of another message must
// not move the dialogue between them.
func (c *Converter) onRange(ctx context.Context, b *bot.Bot, update *models.Update) {
	tgUser, _ := messageUser(update)
	chatID := update.Message.Chat.ID
	initial, ok := c.sessions.check(tgUser, 0, stepAwaitRange)
	if !ok || c.refuseRange(ctx, b, update, initial) {
		return
	}
	r := c.reserveMedia(ctx, b, chatID, tgUser, admission.Single)
	if r == nil {
		return
	}
	defer r.Cancel()
	unlock := c.dialogue.lock(tgUser)
	ctx, release, err := r.Acquire(ctx)
	if err != nil {
		unlock()
		c.out(b).Send(ctx, chatID, textMediaBusy)
		return
	}
	defer release()
	sess, ok := c.sessions.claimGeneration(tgUser, 0, initial.generation, stepAwaitRange)
	if !ok || len(sess.pdfs) == 0 {
		unlock()
		return
	}
	sess.msgID = c.show(ctx, b, chatID, sess.msgID, textConvertProgress, nil)
	unlock()
	c.applyRange(ctx, b, update, sess, release)
}

// applyRange selects the typed pages and sends the result. The caller has claimed
// sess; it goes back when the user can try again. release frees the media slot
// before anything that only talks to the user.
func (c *Converter) applyRange(ctx context.Context, b *bot.Bot, update *models.Update, sess session, release func()) {
	tgUser, _ := messageUser(update)
	chatID, msgID := update.Message.Chat.ID, sess.msgID
	uid, _ := userID(ctx)
	// again puts the session back and asks once more at the bottom of the chat.
	again := func(text string) {
		unlock := c.dialogue.lock(tgUser)
		defer unlock()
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

// refuseRange turns down a selection that cannot fit the page count found when
// the file was checked, and asks again: no download and no media slot for a typo.
// It reports false when the selection fits or the count is unknown; the real
// file decides then.
func (c *Converter) refuseRange(ctx context.Context, b *bot.Bot, update *models.Update, sess session) bool {
	if len(sess.pdfs) == 0 || sess.pdfs[0].pages == 0 {
		return false
	}
	if convert.CheckPageSelection(update.Message.Text, sess.pdfs[0].pages, sess.pdfOp == opKeep) == nil {
		return false
	}
	tgUser, _ := messageUser(update)
	unlock := c.dialogue.lock(tgUser)
	defer unlock()
	current := false
	c.sessions.update(tgUser, func(s *session) {
		current = s.generation == sess.generation && s.step == stepAwaitRange
	})
	if current {
		c.moveDown(ctx, b, update.Message.Chat.ID, tgUser, textPDFBadRange, c.reportable(textPDFBadRange, cancelKeyboard(), scenarioPDF))
	}
	return true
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
	// Download once to check the file; its bytes are not kept.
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
	pages, err := convert.PageCount(pctx, data)
	if err != nil {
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
		s.pdfs = append(s.pdfs, pdfPart{fileID: file.FileID, size: size, pages: pages})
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
	c.moveDown(ctx, b, chatID, tgUser, mergeAddedText(total), pdfKeyboard())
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

// mergeAddedText says how many files a merge has collected.
func mergeAddedText(total int) string {
	return fmt.Sprintf(textPDFMergeAdded, total, plural(total, pluralFileOne, pluralFileFew, pluralFileMany))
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
