package converter

import (
	"context"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/platform/convert"
)

// PDF operations of the menu (conv:q:<docID>:<op>).
const (
	opRotate = "rot"
	opKeep   = "keep"
	opDrop   = "drop"
	opMerge  = "merge"
)

// pdfSource is the PDF an operation works on: a stored document (docID set) or
// a file sent to /convert.
type pdfSource struct {
	docID docsbot.DocumentID
	title string
	part  pdfPart
}

// pdfRequest is a pressed PDF operation. The dialogue message msgID turns into
// the progress note or the next step; fail shows an error on it.
type pdfRequest struct {
	chatID, tgUser int64
	msgID          int
	src            pdfSource
	op             string
	fail           func(msgID int, text string)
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
	c.pdfOperation(ctx, b, pdfRequest{
		chatID: chatID, tgUser: p.tgUser, msgID: p.msgID, op: op,
		// The stored page count is not passed on: nothing has checked this file yet.
		src: pdfSource{docID: doc.ID, title: doc.Title, part: pdfPart{fileID: doc.TgFileID}},
		fail: func(msgID int, text string) {
			c.show(ctx, b, chatID, msgID, text, c.reportable(text, menu, scenarioPDF))
		},
	}, release)
}

// onSessionPDFOp runs an operation of the PDF menu of /convert (a PDF the user
// sent). The file was checked when it arrived, so an operation that needs more
// input asks for it at once, without a download and so without a media slot. For
// a rotation the session is claimed and goes back if the user can retry.
func (c *Converter) onSessionPDFOp(ctx context.Context, b *bot.Bot, p press, op string) {
	if op != opRotate {
		c.advancePDFMenu(ctx, b, p, op)
		return
	}
	chatID, tgUser := p.chatID, p.tgUser
	initial, ok := c.sessions.check(tgUser, p.msgID, stepPDFMenu)
	if !ok {
		c.latePDFTap(ctx, b, p)
		return
	}
	ctx, release, ok := c.admit(ctx, b, chatID, tgUser, admission.Single)
	if !ok {
		return
	}
	defer release()
	sess, ok := c.sessions.claimGeneration(tgUser, p.msgID, initial.generation, stepPDFMenu)
	if !ok {
		c.latePDFTap(ctx, b, p)
		return
	}
	c.pdfOperation(ctx, b, pdfRequest{
		chatID: chatID, tgUser: tgUser, msgID: sess.msgID, op: op,
		src: pdfSource{title: sess.sourceTitle, part: sess.pdfs[0]},
		fail: func(msgID int, text string) {
			c.retry(ctx, b, chatID, tgUser, sess, msgID, text, c.reportable(text, pdfActionsKeyboard(), scenarioPDF))
		},
	}, release)
}

// advancePDFMenu moves the live session from the menu to the step that collects
// the rest of the input. The session is never away, so a second tap cannot take
// the user for one without a dialogue.
func (c *Converter) advancePDFMenu(ctx context.Context, b *bot.Bot, p press, op string) {
	unlock := c.dialogue.lock(p.tgUser)
	defer unlock()
	next := pdfStepOf(op)
	var part pdfPart
	if !c.sessions.advance(p.tgUser, p.msgID, []step{stepPDFMenu}, func(s *session) {
		s.step, s.pdfOp = next.step, op
		part = s.pdfs[0]
	}) {
		c.latePDFTapLocked(ctx, b, p)
		return
	}
	user, _ := userID(ctx)
	c.log.InfoContext(ctx, "pdf session", "user_id", user, "op", op, "pages", part.pages, "in_bytes", part.size)
	c.sessions.setMsg(p.tgUser, c.show(ctx, b, p.chatID, p.msgID, next.prompt, next.kb))
}

// latePDFTap answers a press on the PDF menu that came too late. The lock waits
// for a step that is still being shown.
func (c *Converter) latePDFTap(ctx context.Context, b *bot.Bot, p press) {
	unlock := c.dialogue.lock(p.tgUser)
	defer unlock()
	c.latePDFTapLocked(ctx, b, p)
}

// latePDFTapLocked is latePDFTap for a caller that holds the user's dialogue
// lock. If the pressed message is still the session's dialogue, it is a repeated
// tap, and a stale answer would take away the buttons of the step the first one
// opened. That step is shown again instead: usually nothing changes, but if
// Telegram refused it the first time, the user still looks at the menu.
func (c *Converter) latePDFTapLocked(ctx context.Context, b *bot.Bot, p press) {
	sess, ok := c.sessions.check(p.tgUser, p.msgID, stepAwaitRange, stepMergePDF, stepPDFMenu)
	if !ok {
		c.stale(ctx, b, p)
		return
	}
	if sess.step == stepPDFMenu {
		// Only a rotation gets here: another one has just failed and returned the
		// menu. The user sees its error and live buttons; running the operation
		// again on a tap made before that would hide the error.
		return
	}
	next := pdfStepOf(sess.pdfOp)
	if n := len(sess.pdfs); sess.step == stepMergePDF && n > 1 {
		next.prompt = mergeAddedText(n) // files were added, but the message saying so was not sent
	}
	c.sessions.setMsg(p.tgUser, c.show(ctx, b, p.chatID, p.msgID, next.prompt, next.kb))
}

// pdfOperation downloads the source and runs the operation on it. Rotating gives
// the result at once; the others need more input, so the file is checked now and
// a session waits for the rest. release frees the media slot before anything
// that only talks to the user.
func (c *Converter) pdfOperation(ctx context.Context, b *bot.Bot, r pdfRequest, release func()) {
	switch r.op {
	case opRotate, opKeep, opDrop, opMerge:
	default:
		return
	}
	user, _ := userID(ctx)
	r.msgID = c.show(ctx, b, r.chatID, r.msgID, textConvertProgress, nil)
	data, err := c.download(ctx, r.src.part.fileID)
	if err != nil {
		c.log.ErrorContext(ctx, "convert download document", "err", err, "user_id", user, "doc_id", r.src.docID)
		release()
		r.fail(r.msgID, textConvertDownloadFailed)
		return
	}
	if r.op == opRotate {
		if failure := c.rotatePDF(ctx, b, r, data); failure != "" {
			release()
			r.fail(r.msgID, failure)
		}
		return
	}

	pctx, cancel := context.WithTimeout(ctx, pdfTimeout)
	defer cancel()
	pages, err := convert.PageCount(pctx, data)
	if err != nil {
		c.log.ErrorContext(ctx, "convert pdf", "err", err, "user_id", user, "doc_id", r.src.docID, "op", r.op)
		release()
		r.fail(r.msgID, pdfErrorText(err))
		return
	}
	r.src.part.size, r.src.part.pages = len(data), pages
	release()
	c.openPDFStep(ctx, b, r)
}

// rotatePDF sends the source turned by 90 degrees. It returns the text of the
// failure to show, "" when the result is sent.
func (c *Converter) rotatePDF(ctx context.Context, b *bot.Bot, r pdfRequest, data []byte) string {
	user, _ := userID(ctx)
	pctx, cancel := context.WithTimeout(ctx, pdfTimeout)
	defer cancel()
	out, err := convert.RotatePDF(pctx, data, 90)
	if err != nil {
		c.log.ErrorContext(ctx, "convert pdf", "err", err, "user_id", user, "doc_id", r.src.docID, "op", r.op)
		return pdfErrorText(err)
	}
	c.log.InfoContext(ctx, "pdf converted", "user_id", user, "doc_id", r.src.docID, "op", r.op, "in_bytes", len(data), "out_bytes", len(out))
	name := resultFileName(r.src.title, nameFallbackDocument, nameTagEdited, "pdf")
	if !c.sendResult(ctx, b, r.chatID, r.tgUser, resultFile{name: name, data: out, sourceDoc: r.src.docID, kind: resultPDF}) {
		return textSendFailed
	}
	c.done(ctx, pdfConvertOp(r.op), entryOf(r.src.docID))
	c.finish(ctx, b, r.chatID, r.msgID)
	return ""
}

// pdfStep is a step that collects the rest of a PDF operation's input.
type pdfStep struct {
	step   step
	prompt string
	kb     *models.InlineKeyboardMarkup
}

// pdfStepOf is the step that keep, drop or merge opens.
func pdfStepOf(op string) pdfStep {
	switch op {
	case opMerge:
		return pdfStep{stepMergePDF, textPDFMergePrompt, pdfKeyboard()}
	case opDrop:
		return pdfStep{stepAwaitRange, textPDFDropPrompt, cancelKeyboard()}
	default:
		return pdfStep{stepAwaitRange, textPDFKeepPrompt, cancelKeyboard()}
	}
}

// openPDFStep opens a session for a stored document that pdfOperation has just
// checked; it collects the rest of the input: a page range, or more PDFs.
func (c *Converter) openPDFStep(ctx context.Context, b *bot.Bot, r pdfRequest) {
	user, _ := userID(ctx)
	part := r.src.part
	c.log.InfoContext(ctx, "pdf session", "user_id", user, "doc_id", r.src.docID, "op", r.op, "pages", part.pages, "in_bytes", part.size)
	unlock := c.dialogue.lock(r.tgUser)
	// start replaces the user's own session and never refuses its owner, so the
	// old one is left alone until the new one exists.
	prev, hadPrev := c.sessions.live(r.tgUser)
	if !c.sessions.start(r.tgUser) {
		unlock()
		r.fail(r.msgID, textConvertBusy)
		return
	}
	if hadPrev {
		if prev.msgID != 0 {
			c.out(b).ClearKeyboard(ctx, r.chatID, prev.msgID)
		}
		c.out(b).Send(ctx, r.chatID, textPDFPrevCancelled)
	}
	next := pdfStepOf(r.op)
	c.sessions.update(r.tgUser, func(s *session) {
		s.step, s.pdfOp = next.step, r.op
		s.sourceDoc, s.sourceTitle = r.src.docID, r.src.title
		s.pdfs, s.pdfBytes = []pdfPart{part}, part.size
	})
	c.sessions.setMsg(r.tgUser, c.show(ctx, b, r.chatID, r.msgID, next.prompt, next.kb))
	unlock()
}
