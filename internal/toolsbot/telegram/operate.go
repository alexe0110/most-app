package telegram

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

// operationWait bounds an operation with its download and upload. It ends before
// the handler does, so the outcome can still be shown.
const operationWait = tg.HandlerTimeout - 15*time.Second

// task is one operation on a user's draft.
type task struct {
	user  int64
	draft draft // as claimed: its token is the one of the result's button
	action
	start time.Time
}

// onButton routes a tap on a button of the bot. Buttons of others, of older
// versions and of forwarded messages are dead.
func (h *handlers) onButton(ctx context.Context, b *bot.Bot, u *models.Update) {
	cq := u.CallbackQuery
	code, token, ok := parseButton(cq.Data)
	if !ok {
		h.onDeadButton(ctx, b, u)
		return
	}
	switch code {
	case codeCancel:
		h.onCancelButton(ctx, b, cq, token)
	case codeAgain:
		h.onAgain(ctx, b, cq, token)
	default:
		a, known := actionOf(code)
		if !known {
			h.onDeadButton(ctx, b, u)
			return
		}
		h.onAction(ctx, b, cq, a, token)
	}
}

// refuseTap answers a tap that may not act; false: it may.
func (h *handlers) refuseTap(ctx context.Context, b *bot.Bot, cq *models.CallbackQuery, res tap) bool {
	toast := ""
	switch res {
	case tapOK:
		return false
	case tapGone:
		toast = toastGone
	case tapMoved:
		toast = toastMoved
	case tapBusy:
		toast = toastBusy
	}
	h.out(b).Answer(ctx, cq.ID, tg.WithToast(toast))
	return true
}

// onAction runs an operation on the draft, to the end: updates are handled in
// parallel, so commands are answered meanwhile.
func (h *handlers) onAction(ctx context.Context, b *bot.Bot, cq *models.CallbackQuery, a action, token string) {
	work, cancel := context.WithTimeout(ctx, operationWait)
	defer cancel()
	d, res := h.dialogs.claim(cq.From.ID, token, messageOf(cq), cancel)
	if h.refuseTap(ctx, b, cq, res) {
		return
	}
	defer h.dialogs.end(cq.From.ID, d.token) // even if the operation panics
	t := task{user: cq.From.ID, draft: d, action: a, start: time.Now()}
	h.out(b).Answer(ctx, cq.ID)
	t.draft.msg = h.show(ctx, b, d, textWorking, oneButton(btnCancel, codeCancel, d.token))

	out, err := h.Svc.Run(work, t.job())
	defer out.Release()
	again := 0
	if err == nil {
		again, err = h.deliver(work, b, t, out)
	}
	h.logOutcome(ctx, t, out, err)
	out.Release() // the rest only talks to the user
	h.report(ctx, b, t, again, err)
}

func (t task) job() toolsbot.Job {
	files := make([]string, len(t.draft.images))
	for i, img := range t.draft.images {
		files[i] = img.fileID
	}
	return toolsbot.Job{User: strconv.FormatInt(t.user, 10), Operation: t.op, Files: files, MaxBytes: t.maxBytes}
}

// deliver sends the result once, with a button for a repeat while its draft
// lives, and returns the message with that button, 0 if there is none. A failure
// is ErrNotSent if Telegram refused the file; after any other it may have arrived,
// so it is never sent again unasked.
func (h *handlers) deliver(ctx context.Context, b *bot.Bot, t task, res toolsbot.Result) (again int, err error) {
	var opts []tg.MsgOpt
	repeatable := h.dialogs.holds(t.user, t.draft.token)
	if repeatable {
		opts = append(opts, tg.WithKeyboard(oneButton(btnAgain, codeAgain, t.draft.token)))
	}
	doc := tg.Document{Name: resultName(t.draft.images, t.op, time.Now()), Data: res.Data}
	msg, err := h.out(b).TrySendDocument(ctx, t.draft.chat, doc, caption(t.action, res), opts...)
	switch {
	case err == nil && repeatable:
		return msg, nil
	case err == nil:
		return 0, nil
	case tg.IsRefusal(err):
		return 0, fmt.Errorf("%w: %w", toolsbot.ErrNotSent, err)
	}
	return 0, fmt.Errorf("%w: %w", toolsbot.ErrDeliveryUnknown, err)
}

// report turns the progress message into the outcome and moves the draft on: a
// finished one waits for a repeat, a failed one gets its actions back. again is the
// message with the button for a repeat, 0 if there is none.
func (h *handlers) report(ctx context.Context, b *bot.Bot, t task, again int, err error) {
	d := t.draft
	switch toolsbot.OutcomeOf(err) {
	case toolsbot.OutcomeDone:
		h.dialogs.settle(t.user, d.token, phaseDone, again)
		h.shown(ctx, b, t.user, d, again)
		if d.msg != 0 { // no new message in its place: it would come below the file
			h.out(b).Edit(ctx, d.chat, d.msg, textDone, tg.WithKeyboard(nil))
		}
	case toolsbot.OutcomeCanceled:
		h.dialogs.end(t.user, d.token)
		h.show(ctx, b, d, textStopped, nil)
	case toolsbot.OutcomeDeliveryUnknown:
		if _, ok := h.dialogs.settle(t.user, d.token, phaseDone, d.msg); ok {
			msg := h.show(ctx, b, d, textUnsure+" "+fmt.Sprintf(textUnsureAgain, btnAgain), oneButton(btnAgain, codeAgain, d.token))
			h.shown(ctx, b, t.user, d, msg)
			return
		}
		h.show(ctx, b, d, textUnsure+" "+textUnsureResend, nil)
	default:
		text := failureText(t, err)
		next, ok := h.dialogs.settle(t.user, d.token, phaseOpen, d.msg)
		if !ok {
			h.show(ctx, b, d, text+"\n\n"+textSendAgain, nil)
			return
		}
		msg := h.show(ctx, b, next, text+"\n\n"+textChooseAgain, menuKeyboard(next, h.Svc.Operations()))
		h.shown(ctx, b, t.user, next, msg)
	}
}

// show rewrites the draft's message, or sends another one if that fails, and
// returns the id of the one the user sees.
func (h *handlers) show(ctx context.Context, b *bot.Bot, d draft, text string, kb *models.InlineKeyboardMarkup) int {
	if d.msg != 0 {
		out := h.out(b)
		err := out.TryEdit(ctx, d.chat, d.msg, text, tg.WithKeyboard(kb))
		if err == nil {
			return d.msg
		}
		out.LogFailure(ctx, slog.LevelWarn, "edit telegram message", err)
		if tg.IsBlocked(err) {
			return 0
		}
	}
	return h.send(ctx, b, d.chat, text, tg.WithKeyboard(kb))
}

// onAgain brings the actions back for the files of a finished operation.
func (h *handlers) onAgain(ctx context.Context, b *bot.Bot, cq *models.CallbackQuery, token string) {
	d, res := h.dialogs.reopen(cq.From.ID, token)
	if h.refuseTap(ctx, b, cq, res) {
		return
	}
	h.out(b).Answer(ctx, cq.ID)
	h.present(ctx, b, cq.From.ID, d, nil)
}

// onCancelButton drops the draft, or stops the operation its message is about.
func (h *handlers) onCancelButton(ctx context.Context, b *bot.Bot, cq *models.CallbackQuery, token string) {
	ended, res := h.dialogs.cancelTap(cq.From.ID, token)
	if h.refuseTap(ctx, b, cq, res) {
		return
	}
	h.out(b).Answer(ctx, cq.ID)
	if ended.open { // a running operation reports for itself
		h.show(ctx, b, draft{chat: chatOf(cq), msg: messageOf(cq)}, textDropped, nil)
	}
}

// onCancel handles /cancel: it drops the draft with the albums on their way to it
// and stops the operation, whatever of them there is.
func (h *handlers) onCancel(ctx context.Context, b *bot.Bot, u *models.Update) {
	chat := u.Message.Chat.ID
	arriving := h.on() && h.albums.drop(chat) // before the draft: one that has just ended is in it
	ended := h.dialogs.cancel(u.Message.From.ID)
	if ended.msg != 0 {
		h.out(b).ClearKeyboard(ctx, chat, ended.msg)
	}
	text := textCancel
	switch {
	case ended.running:
		text = textStopping
	case ended.open || arriving:
		text = textDropped
	}
	h.send(ctx, b, chat, text)
}

// logOutcome writes the one line of a finished operation: fixed words, counts and
// sizes, nothing about the user or the files.
func (h *handlers) logOutcome(ctx context.Context, t task, res toolsbot.Result, err error) {
	outcome := toolsbot.OutcomeOf(err)
	attrs := []any{
		"op", t.op, "outcome", outcome, "duration_ms", time.Since(t.start).Milliseconds(),
		"inputs", len(t.draft.images), "in_bytes", res.InBytes, "out_bytes", len(res.Data),
	}
	level := slog.LevelInfo
	switch outcome {
	case toolsbot.OutcomeFailed:
		level = slog.LevelError
	case toolsbot.OutcomeDownloadFailed, toolsbot.OutcomeNotSent, toolsbot.OutcomeDeliveryUnknown:
		if !tg.IsBlocked(err) {
			level = slog.LevelWarn
		}
	}
	if level != slog.LevelInfo {
		attrs = append(attrs, "err", err) // platform/tg has taken ids and paths out of it
	}
	h.Log.Log(ctx, level, "file operation finished", attrs...)
}

// messageOf is the id of the message with the pressed button, 0 when unknown.
func messageOf(cq *models.CallbackQuery) int {
	switch m := cq.Message; {
	case m.Message != nil:
		return m.Message.ID
	case m.InaccessibleMessage != nil:
		return m.InaccessibleMessage.MessageID
	}
	return 0
}

// chatOf is the private chat of the pressed button.
func chatOf(cq *models.CallbackQuery) int64 {
	if m := cq.Message.Message; m != nil {
		return m.Chat.ID
	}
	return cq.From.ID // the id of a private chat is the id of the user
}
