package telegram

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// onAlbumEmoji starts the batch with the emoji the user picked.
func (h *handlers) onAlbumEmoji(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, rest string) {
	tok, emoji, ok := parseEmojiData(rest)
	if !ok {
		h.out(b).Answer(ctx, q.ID)
		return
	}
	h.tapAlbum(ctx, b, q, albumTap{tok: tok, stage: albumWaiting, act: func(a album) {
		h.runLater(h.startAlbum(workOf(ctx), b, a, []string{emoji}))
	}})
}

// onAlbumRetry adds the images that were surely not added, with the same emoji.
func (h *handlers) onAlbumRetry(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, tok string) {
	h.tapAlbum(ctx, b, q, albumTap{tok: tok, stage: albumFailed, act: func(a album) {
		h.runLater(h.startAlbum(workOf(ctx), b, a, a.emoji))
	}})
}

// onAlbumCancel ends the choice for the album; nothing more is added.
func (h *handlers) onAlbumCancel(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, tok string) {
	h.tapAlbum(ctx, b, q, albumTap{tok: tok, stage: albumWaiting, act: func(a album) {
		a.stage, a.images = albumDone, nil
		h.st.setAlbum(&a)
		text := textAlbumCancel
		if a.intro != "" {
			text = a.intro + "\n\n" + textAlbumCancelRest
		}
		h.show(ctx, b, a.key.chat, a.msg, text, tg.WithKeyboard(batchKeyboard(a.packs, h.Svc.ShortTitle, "")))
	}})
}

// onAlbumStop lets the running batch start no other image.
func (h *handlers) onAlbumStop(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, tok string) {
	h.tapAlbum(ctx, b, q, albumTap{tok: tok, stage: albumRunning, toast: textBatchStopping, act: func(a album) { a.stop() }})
}

// albumTap is a tap on a button of an album's screen.
type albumTap struct {
	tok   string
	stage albumStage  // when the button means something
	act   func(album) // runs under the dialogue lock
	toast string      // the answer, "" for none
}

// tapAlbum acts on a tap on the current screen of the user's album; a tap on any
// other one only says so.
func (h *handlers) tapAlbum(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, t albumTap) {
	unlock, locked := h.st.lock(ctx, q.From.ID)
	if !locked {
		return
	}
	if a, ok := h.st.albumBy(t.tok, q.From.ID, t.stage); ok {
		t.act(a)
	} else {
		t.toast = h.albumGone(t.tok)
	}
	unlock()
	ctx, cancel := context.WithTimeout(ctx, replyBudget)
	defer cancel()
	h.out(b).Answer(ctx, q.ID, tg.WithToast(t.toast))
}

func (h *handlers) albumGone(tok string) string {
	_, used := h.st.used.Get(tok)
	_, active := h.st.albumToks.Get(tok)
	if used || active {
		return textActionGone
	}
	return textAlbumGone
}

// runLater runs f on a timer's goroutine: a batch takes minutes and may wait for
// another one, so it must not hold one of the update workers all users share.
func (h *handlers) runLater(f func()) { h.AlbumTimer(0, f) }

// startAlbum makes the album's batch the current step, under the dialogue lock,
// and returns the batch, to run without the lock. The result of the batch before
// it stays in the chat: nothing else tells what that one added, and what it is
// not sure of.
func (h *handlers) startAlbum(work context.Context, b *bot.Bot, a album, emoji []string) func() {
	waits := h.st.adding(a.key.user)
	next, stop := context.WithCancel(work)
	a.rest = a.stage == albumFailed || a.intro != ""
	a.below = a.below || a.rest
	a.stage, a.emoji, a.stop = albumRunning, emoji, stop
	h.st.setAlbum(&a)
	if a.msg == 0 || a.below { // if the batch ends with a question, it is where the status is
		h.st.askedNow(a.key.user, prompt{album: a.key})
	}
	return func() {
		defer stop()
		defer h.endBroken(work, a)
		h.runAlbum(work, next, b, a, waits)
	}
}

// endBroken ends an album whose batch panicked: nobody else would, and until it
// expires its buttons would promise what cannot happen. After any other end the
// album is at another step already.
func (h *handlers) endBroken(work context.Context, a album) {
	if _, ok := h.st.albumBy(a.tok, a.key.user, albumRunning); !ok {
		return
	}
	ctx, cancel := replyCtx(work)
	defer cancel()
	if unlock, locked := h.st.lock(ctx, a.key.user); locked {
		defer unlock()
	}
	h.st.dropBatch(a)
}

// runAlbum adds the album's images and shows the result. It holds no lock of the
// dialogue: the user goes on with other things meanwhile. Only their other work
// on images is refused while one of the album is being added (explainTo).
func (h *handlers) runAlbum(work, next context.Context, b *bot.Bot, a album, waits bool) {
	ctx, cancel := context.WithTimeout(work, tg.HandlerTimeout)
	defer cancel()
	u, ok := userOf(ctx, &models.User{ID: a.key.user})
	if !ok {
		return
	}
	if a.below {
		h.leaveMessage(ctx, b, a)
		a.msg = 0
	}
	p := &batchProgress{total: len(a.images), shown: 1, stop: oneButton(btnStop, cbAlbumStop+a.tok), flight: make(chan struct{}, 1)}
	text := p.text(1)
	if waits {
		text, p.shown = textBatchWait, 0
	}
	a.msg = h.show(ctx, b, a.key.chat, a.msg, text, tg.WithKeyboard(p.stop))

	files := make([]string, len(a.images))
	for i, img := range a.images {
		files[i] = img.fileID
	}
	res := h.Svc.AddBatch(ctx, next, u, stickerbot.Batch{Files: files, Emoji: a.emoji},
		func(n int) { h.showProgress(ctx, b, a, p, n) })
	h.logBatch(ctx, u, res)
	a.msg = h.endProgress(ctx, b, a, p)
	h.finishAlbum(work, b, a, res)
}

// leaveMessage takes the album's buttons off the message it has answered; the
// links to the packs its text names stay.
func (h *handlers) leaveMessage(ctx context.Context, b *bot.Bot, a album) {
	ctx, cancel := context.WithTimeout(ctx, progressWait)
	defer cancel()
	h.out(b).SetKeyboard(ctx, a.key.chat, a.msg, batchKeyboard(a.packs, h.Svc.ShortTitle, ""))
}

// progressWait bounds an edit of the progress: nobody waits for it but the result.
const progressWait = 3 * time.Second

// batchProgress is the status message of a running batch.
type batchProgress struct {
	total, shown int
	stop         *models.InlineKeyboardMarkup
	flight       chan struct{} // holds the edit in flight, one at a time
	off          atomic.Bool   // an edit failed: no more of them
	unclear      atomic.Bool   // it may still arrive, over whatever the message shows then
}

func (p *batchProgress) text(n int) string { return progressText(n, p.total) }

// showProgress edits the status without holding the batch up: a number that
// comes while the last edit is still in flight is skipped.
func (h *handlers) showProgress(ctx context.Context, b *bot.Bot, a album, p *batchProgress, n int) {
	if a.msg == 0 || n == p.shown || p.off.Load() {
		return
	}
	select {
	case p.flight <- struct{}{}:
	default:
		return
	}
	p.shown = n
	go h.editProgress(ctx, b, a, p, n)
}

// editProgress runs on a goroutine of its own, so it recovers by itself. It
// frees p.flight whatever happens: endProgress waits for it.
func (h *handlers) editProgress(ctx context.Context, b *bot.Bot, a album, p *batchProgress, n int) {
	defer func() { <-p.flight }()
	defer func() {
		if r := recover(); r != nil {
			p.off.Store(true)
			p.unclear.Store(true)
			h.Log.ErrorContext(ctx, "panic in album progress", "recover", r)
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, progressWait)
	defer cancel()
	out := h.out(b)
	if err := out.TryEdit(ctx, a.key.chat, a.msg, p.text(n), tg.WithKeyboard(p.stop)); err != nil {
		p.off.Store(true)
		p.unclear.Store(!tg.IsRefusal(err))
		out.LogFailure(ctx, slog.LevelInfo, "edit album progress", err)
	}
}

// endProgress waits for the last edit and returns the message for the result: a
// new one if a lost edit could still cover it, the status then goes away.
func (h *handlers) endProgress(ctx context.Context, b *bot.Bot, a album, p *batchProgress) int {
	p.flight <- struct{}{} // never taken out: the batch is over
	if !p.unclear.Load() {
		return a.msg
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), progressWait)
	defer cancel()
	out := h.out(b)
	out.LogFailure(ctx, slog.LevelWarn, "delete album progress", out.TryDelete(ctx, a.key.chat, a.msg))
	return 0
}

// logBatch logs the failures of a batch, each as a lone picture's, and its
// numbers.
func (h *handlers) logBatch(ctx context.Context, u stickerbot.User, res stickerbot.BatchResult) {
	for _, i := range res.Items {
		if i.Err != nil {
			h.logFailure(ctx, "add album sticker", i.Err)
		}
	}
	level, halt := slog.LevelInfo, res.Halt
	switch {
	case res.Count(stickerbot.BatchUncertain) > 0:
		halt = nil // logged above, with its image
	case errors.Is(halt, stickerbot.ErrBatchBroken):
		level = slog.LevelWarn
	}
	h.Log.Log(ctx, level, "album added", "user_id", u.ID, "images", len(res.Items),
		"added", res.Count(stickerbot.BatchAdded), "failed", res.Count(stickerbot.BatchFailed),
		"uncertain", res.Count(stickerbot.BatchUncertain), "not_started", res.Count(stickerbot.BatchNotStarted), "halt", halt)
}

// resultWait bounds the wait of a batch's result for the dialogue. A tap may
// hold the dialogue while it waits for the pack, and an image of the user's next
// album holds the pack for its whole download, render and calls, about
// batchReserve in the domain. The tap itself gives up after tg.HandlerTimeout, so
// waiting that long is enough, and it holds up no one: the batch runs on a timer.
const resultWait = tg.HandlerTimeout

// finishAlbum shows the result. The images that were surely not added stay with
// the album: for «Повторить» or, if Telegram refused the emoji, for another
// choice. Without the album (the user deleted their data) there is only the
// text, and so without the lock: a choice then could race a newer one. The batch
// may have used up its own time, so the wait is only cut short by a shutdown.
func (h *handlers) finishAlbum(work context.Context, b *bot.Bot, a album, res stickerbot.BatchResult) {
	ctx, cancel := context.WithTimeout(work, resultWait)
	defer cancel()
	unlock, locked := h.st.lock(ctx, a.key.user)
	if locked {
		defer unlock()
	}
	cur, known := h.st.albums.Get(a.key) // a late part may have changed it
	report := batchReport{res: res, rest: a.rest, short: h.Svc.ShortTitle}
	if !a.noted {
		report.notes = skipText(a.skips)
	}
	if !locked || !known || cur.tok != a.tok {
		h.st.dropBatch(a)
		h.show(ctx, b, a.key.chat, a.msg, report.text(), tg.WithKeyboard(batchKeyboard(res.Packs, h.Svc.ShortTitle, "")))
		return
	}
	cur.images, cur.bytes = left(a.images, res)
	cur.msg, cur.below, cur.stop, cur.intro, cur.packs = a.msg, false, nil, "", res.Packs
	cur.noted, cur.skips = true, albumSkips{} // the report has them
	switch {
	case len(cur.images) == 0:
		cur.stage = albumDone
	case errors.Is(res.Halt, stickerbot.ErrBadEmoji):
		cur.intro = report.text()
		h.askAlbum(ctx, b, cur)
		return
	default:
		cur.stage = albumFailed
		report.retry = len(cur.images)
	}
	h.st.setAlbum(&cur)
	tok := ""
	if report.retry > 0 {
		tok = cur.tok
	}
	cur.msg = h.show(ctx, b, a.key.chat, a.msg, report.text(), tg.WithKeyboard(batchKeyboard(res.Packs, h.Svc.ShortTitle, tok)))
	h.st.albums.Set(cur.key, cur)
}

// left is the images another try may add, in order, and their declared size.
// There are none while a new set may exist unknown to the bot: the try would
// start one more. The user looks first, as after a lone picture.
func left(images []albumPart, res stickerbot.BatchResult) ([]albumPart, int64) {
	if errors.Is(res.Halt, stickerbot.ErrSetUnconfirmed) {
		return nil, 0
	}
	var out []albumPart
	var size int64
	for i, item := range res.Items {
		if item.Retry() {
			out = append(out, images[i])
			size += images[i].size
		}
	}
	return out, size
}
