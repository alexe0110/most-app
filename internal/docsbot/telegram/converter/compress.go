package converter

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/go-telegram/bot"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// finishPDF renders the collected photos into a PDF. The session is claimed
// first, so a double «Готово» builds it once; it goes back when the user can
// retry. The dialogue lock covers the claim and the progress note, so a photo
// arriving at the same time can't move the dialogue under them.
func (c *Converter) finishPDF(ctx context.Context, b *bot.Bot, p press) {
	user, chatID := p.tgUser, p.chatID
	if _, ok := c.sessions.check(user, p.msgID, stepCollectPDF); !ok {
		c.stale(ctx, b, p)
		return
	}
	r := c.reserveMedia(ctx, b, chatID, user, admission.Batch)
	if r == nil {
		return
	}
	defer r.Cancel()
	unlock := c.dialogue.lock(user)
	msgID := p.msgID
	sess, ok := c.sessions.check(user, msgID, stepCollectPDF)
	if !ok {
		unlock()
		c.stale(ctx, b, p)
		return
	}
	if len(sess.images) == 0 {
		unlock()
		c.out(b).Send(ctx, chatID, textConvertNoImages)
		return
	}
	ctx, release, err := r.Acquire(ctx)
	if err != nil {
		unlock()
		c.out(b).Send(ctx, chatID, textMediaBusy)
		return
	}
	defer release()
	sess, ok = c.sessions.claimGeneration(user, msgID, sess.generation, stepCollectPDF)
	if !ok {
		unlock()
		release()
		c.stale(ctx, b, p)
		return
	}
	pending := sess.orderedImages()
	msgID = c.show(ctx, b, chatID, msgID, textConvertProgress, nil)
	unlock()

	// The declared sizes are not trusted: the real total is checked as the pages arrive.
	// The downloads share one budget well under the handler timeout, so the error
	// below can still be shown on a live ctx when Telegram is slow.
	dlCtx, cancel := context.WithTimeout(ctx, photosDownloadBudget)
	defer cancel()
	images := make([][]byte, 0, len(pending))
	total := 0
	for _, img := range pending {
		data, err := c.downloadLimited(dlCtx, img.fileID, maxAlbumBytes-total)
		if total > 0 && errors.Is(err, tg.ErrFileTooLarge) {
			c.show(ctx, b, chatID, msgID, fmt.Sprintf(textPhotosOverLimit, maxAlbumBytes>>20), nil)
			return
		}
		if err != nil {
			c.log.ErrorContext(ctx, "convert download photo", "err", err, "user_id", user)
			release()
			c.retry(ctx, b, chatID, user, sess, msgID, textConvertDownloadFailed, pdfKeyboard())
			return
		}
		total += len(data)
		images = append(images, data)
	}

	ictx, cancelImage := context.WithTimeout(ctx, imageTimeout)
	pdf, err := convert.ImagesToPDF(ictx, images)
	cancelImage()
	if err != nil {
		c.log.ErrorContext(ctx, "convert images to pdf", "err", err, "user_id", user, "pages", len(images))
		release()
		c.retry(ctx, b, chatID, user, sess, msgID, convertErrorText(err), pdfKeyboard())
		return
	}

	name := scanName(c.now())
	if !c.sendResult(ctx, b, chatID, user, resultFile{name: name, data: pdf, kind: resultPDF}) {
		release()
		c.retry(ctx, b, chatID, user, sess, msgID, textSendFailed, c.reportable(textSendFailed, pdfKeyboard(), scenarioCompress))
		return
	}
	c.done(ctx, docsbot.ConvertPhotoPDF, docsbot.ConvertStandalone)
	c.finish(ctx, b, chatID, msgID)
}

// finishCompress compresses a PNG after the user chooses the output format.
func (c *Converter) finishCompress(ctx context.Context, b *bot.Bot, p press, format convert.Format) {
	if !c.compress(ctx, b, p.chatID, p.tgUser, compressionChoice{msgID: p.msgID, at: stepChooseFormat, format: format}) {
		c.stale(ctx, b, p)
	}
}

type compressionChoice struct {
	msgID  int
	at     step
	target int
	format convert.Format
}

// compress claims the actual session before doing expensive work. A limit
// choice on PNG just opens the format menu and needs no process slot.
func (c *Converter) compress(ctx context.Context, b *bot.Bot, chatID, user int64, choice compressionChoice) bool {
	initial, ok := c.sessions.check(user, choice.msgID, choice.at)
	if !ok {
		return false
	}
	var r *admission.Reservation
	if choice.target == 0 || !initial.inputPNG {
		r = c.reserveMedia(ctx, b, chatID, user, admission.Single)
		if r == nil {
			return true
		}
		defer r.Cancel()
	}
	unlock := c.dialogue.lock(user)
	sess, ok := c.sessions.check(user, choice.msgID, choice.at)
	if !ok || sess.sourceFileID == "" {
		unlock()
		return false
	}
	if choice.target > 0 && sess.inputPNG {
		advanced := false
		ok = c.sessions.advance(user, choice.msgID, []step{choice.at}, func(s *session) {
			if s.generation != sess.generation {
				return
			}
			advanced = true
			s.maxBytes, s.step = choice.target, stepChooseFormat
		})
		if !ok || !advanced {
			unlock()
			return false
		}
		if choice.msgID == 0 {
			c.moveDown(ctx, b, chatID, user, textConvertChooseFormat, formatKeyboard())
		} else {
			c.sessions.setMsg(user, c.show(ctx, b, chatID, choice.msgID, textConvertChooseFormat, formatKeyboard()))
		}
		unlock()
		return true
	}
	if r == nil {
		// A different session may have replaced the snapshot while we waited.
		r = c.reserveMedia(ctx, b, chatID, user, admission.Single)
		if r == nil {
			unlock()
			return true
		}
		defer r.Cancel()
	}
	ctx, release, err := r.Acquire(ctx)
	if err != nil {
		unlock()
		c.out(b).Send(ctx, chatID, textMediaBusy)
		return true
	}
	defer release()
	sess, ok = c.sessions.claimGeneration(user, choice.msgID, sess.generation, choice.at)
	if !ok {
		unlock()
		return false
	}
	msgID := c.show(ctx, b, chatID, sess.msgID, textConvertProgress, nil)
	unlock()

	maxBytes := sess.maxBytes
	if choice.target > 0 {
		maxBytes = choice.target
	}
	format := choice.format

	// An error puts the user back at the last question that was asked.
	retryKB := formatKeyboard()
	if !sess.inputPNG {
		retryKB = limitKeyboard()
		sess.step = stepChooseLimit
	}
	src, err := c.download(ctx, sess.sourceFileID)
	if err != nil {
		c.log.ErrorContext(ctx, "convert download image", "err", err, "user_id", user)
		release()
		c.retry(ctx, b, chatID, user, sess, msgID, textConvertDownloadFailed, retryKB)
		return true
	}
	if compressUseless(len(src), maxBytes, 0) {
		release()
		c.retry(ctx, b, chatID, user, sess, msgID, compressNothingText(maxBytes), retryKB)
		return true
	}
	ictx, cancelImage := context.WithTimeout(ctx, imageTimeout)
	out, err := convert.Compress(ictx, src, maxBytes, format)
	cancelImage()
	if err != nil {
		c.log.ErrorContext(ctx, "convert compress", "err", err)
		release()
		c.retry(ctx, b, chatID, user, sess, msgID, convertErrorText(err), retryKB)
		return true
	}

	if compressUseless(len(src), maxBytes, len(out)) {
		c.log.InfoContext(ctx, "compression did not help", "user_id", user, "in_bytes", len(src), "out_bytes", len(out))
		release()
		c.retry(ctx, b, chatID, user, sess, msgID, compressNothingText(maxBytes), retryKB)
		return true
	}
	if len(out) > maxBytes {
		c.out(b).Send(ctx, chatID, fmt.Sprintf(textConvertBestEffort, len(out)/1_024))
	}
	name := resultFileName(sess.sourceTitle, nameFallbackPhoto, nameTagCompressed, formatExt(format))
	if !c.sendResult(ctx, b, chatID, user, resultFile{name: name, data: out, kind: resultCompressed, caption: compressedCaption(len(src), len(out))}) {
		release()
		c.retry(ctx, b, chatID, user, sess, msgID, textSendFailed, c.reportable(textSendFailed, retryKB, scenarioCompress))
		return true
	}
	c.done(ctx, docsbot.ConvertCompress, docsbot.ConvertStandalone)
	c.finish(ctx, b, chatID, msgID)
	return true
}

// compressUseless reports whether compressing an image of before bytes to limit
// cannot help: it already fits, or, once the result is known (after > 0), it is
// not smaller. Both compress paths use it, so neither sends a bigger file.
func compressUseless(before, limit, after int) bool {
	return before <= limit || (after > 0 && after >= before)
}

// compressNothingText tells the user that compressing to limit changes nothing.
func compressNothingText(limit int) string {
	return fmt.Sprintf(textCompressNothing, humanSize(int64(limit)))
}

// scanName is the file name of a PDF made from photos: "Скан 10.11.2026.pdf".
func scanName(now time.Time) string { return fmt.Sprintf(nameScan, now.Format("02.01.2006")) }
