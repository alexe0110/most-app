package telegram

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/platform/convert"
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
	if ok && code == codeKeepIt {
		h.onKeepIt(ctx, b, u)
		return
	}
	if !ok || !h.on() {
		h.onDeadButton(ctx, b, u)
		return
	}
	switch code {
	case codeCancel:
		h.onCancelButton(ctx, b, cq, token)
	case codeAgain:
		h.onAgain(ctx, b, cq, token)
	case codeBack:
		h.onBack(ctx, b, cq, token)
	case codeRotate:
		h.onStep(ctx, b, cq, token, next{step: stepRotate})
	case codeSize:
		h.onStep(ctx, b, cq, token, next{step: stepSize})
	case codeCustom:
		h.onStep(ctx, b, cq, token, next{step: stepCustom})
	case codeAsJPG:
		h.onFormat(ctx, b, cq, convert.JPEG, token)
	case codeAsPNG:
		h.onFormat(ctx, b, cq, convert.PNG, token)
	case codeKeep:
		h.onAskPages(ctx, b, cq, token, stepKeep)
	case codeDrop:
		h.onAskPages(ctx, b, cq, token, stepDrop)
	default:
		switch a, known := actionOf(code); {
		case !known:
			h.onDeadButton(ctx, b, u)
		case a.op == toolsbot.OpCompress:
			h.onSize(ctx, b, cq, a, token)
		default:
			h.onAction(ctx, b, cq, a, token)
		}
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
	h.out(b).Answer(ctx, cq.ID)
	h.operate(ctx, work, b, task{user: cq.From.ID, draft: d, action: a, start: time.Now()})
}

// operate does the claimed task within work and shows the outcome.
func (h *handlers) operate(ctx, work context.Context, b *bot.Bot, t task) {
	t.draft.msg = message{id: h.progress(ctx, b, t.draft, textWorking)}

	out, err := h.Svc.Run(work, t.job())
	defer out.Release()
	var s sent
	if err == nil {
		s, err = h.deliver(work, b, t, out)
	}
	h.logOutcome(ctx, t, out, err)
	out.Release() // the rest only talks to the user
	h.report(ctx, b, t, s.live, err)
	if err == nil && s.cut {
		h.sendFieldList(ctx, b, t, out.Found)
	}
}

// userKey names a user in the media budget.
func userKey(user int64) string { return strconv.FormatInt(user, 10) }

func (t task) job() toolsbot.Job {
	ids := make([]string, len(t.draft.files))
	for i, f := range t.draft.files {
		ids[i] = f.fileID
	}
	return toolsbot.Job{
		User: userKey(t.user), Operation: t.op, Files: ids,
		MaxBytes: t.maxBytes, Format: t.format, Degrees: t.degrees, Pages: t.pages,
	}
}

// sent is a result that Telegram has taken.
type sent struct {
	live message // the one with it if the draft has buttons on it
	cut  bool    // «О файле»: not every field fit the message
}

// deliver sends the result once: the screen «О файле» or a file, with a button for a
// repeat while its draft lives and the way to Most Files. A failure is ErrNotSent if
// Telegram refused it; after any other it may have arrived, so it is never sent again
// unasked.
func (h *handlers) deliver(ctx context.Context, b *bot.Bot, t task, res toolsbot.Result) (sent, error) {
	if t.op == toolsbot.OpFileInfo {
		return h.sendInfo(ctx, b, t, res.Found)
	}
	token := ""
	repeatable := h.dialogs.holds(t.user, t.draft.token)
	if repeatable {
		token = t.draft.token
	}
	doc := tg.Document{Name: resultName(t.draft.files, t.action, res.Found.Type, time.Now()), Data: res.Data}
	msg, err := h.out(b).TrySendDocument(ctx, t.draft.chat, doc, caption(t.action, res), tg.WithHTML(), tg.WithKeyboard(h.resultKeyboard(token)))
	return delivered(message{id: msg, file: true}, repeatable, false, err)
}

// delivered is what became of a result sent as msg; live: the draft has buttons on it.
func delivered(msg message, live, cut bool, err error) (sent, error) {
	switch {
	case err == nil && live:
		return sent{live: msg, cut: cut}, nil
	case err == nil:
		return sent{cut: cut}, nil
	case tg.IsRefusal(err):
		return sent{}, fmt.Errorf("%w: %w", toolsbot.ErrNotSent, err)
	}
	return sent{}, fmt.Errorf("%w: %w", toolsbot.ErrDeliveryUnknown, err)
}

// report tells the outcome in the progress message and moves the draft on: a finished
// one waits for a repeat, one whose file was looked into for its next action,
// and a failed one gets its actions back. live is the message of the result with
// buttons, if there is one.
func (h *handlers) report(ctx context.Context, b *bot.Bot, t task, live message, err error) {
	d := t.draft
	switch toolsbot.OutcomeOf(err) {
	case toolsbot.OutcomeDone:
		h.dialogs.settle(t.user, d.token, afterResult(t.op, live))
		h.shown(ctx, b, t.user, d, live)
		h.clearProgress(ctx, b, d)
	case toolsbot.OutcomeCanceled:
		h.dialogs.end(t.user, d.token)
		h.show(ctx, b, d, textStopped, nil)
	case toolsbot.OutcomeDeliveryUnknown:
		if _, ok := h.dialogs.settle(t.user, d.token, afterResult(t.op, d.msg)); ok {
			msg := h.show(ctx, b, d, unsureText(fmt.Sprintf(partUnsureAgain, btnAgain)), oneButton(btnAgain, codeAgain, d.token))
			h.shown(ctx, b, t.user, d, message{id: msg})
			return
		}
		h.show(ctx, b, d, unsureText(partUnsureResend), nil)
	default:
		reason := failureText(t, err)
		// A refusal for the load is no attempt: the files may still be being collected.
		reopened, ok := h.dialogs.settle(t.user, d.token, next{phase: phaseOpen, tried: !admission.Rejected(err), step: stepMenu, msg: d.msg})
		if !ok {
			h.show(ctx, b, d, notDoneText(reason, textSendAgain), nil)
			return
		}
		msg := h.show(ctx, b, reopened, notDoneText(reason, textChooseAgain), menuKeyboard(reopened, h.Svc.Operations()))
		h.shown(ctx, b, t.user, reopened, message{id: msg})
	}
}

// clearProgress removes the progress message once the result is in the chat: the result says
// «Готово» itself. A message that cannot be deleted is rewritten; no new one takes its
// place, for it would come below the result.
func (h *handlers) clearProgress(ctx context.Context, b *bot.Bot, d draft) {
	if d.msg.id == 0 {
		return
	}
	out := h.out(b)
	err := out.TryDelete(ctx, d.chat, d.msg.id)
	if err != nil && !tg.IsRefusal(err) {
		err = tg.PrivateAPIError("deleteMessage", err)
	}
	out.LogFailure(ctx, slog.LevelWarn, "delete telegram message", err)
	if err != nil && !tg.IsBlocked(err) && !tg.IsMessageGone(err) {
		out.Edit(ctx, d.chat, d.msg.id, textBelow, nil)
	}
}

// afterResult is what a result that is out, or may be, leaves of its draft: the buttons
// of «О файле» act on the file at once, a file waits for a repeat.
func afterResult(op toolsbot.Operation, msg message) next {
	if op == toolsbot.OpFileInfo {
		return next{phase: phaseOpen, tried: true, step: stepInfo, msg: msg}
	}
	return next{phase: phaseDone, tried: true, msg: msg}
}

// show rewrites the draft's message, or sends another one if that fails, and
// returns the id of the one the user sees.
func (h *handlers) show(ctx context.Context, b *bot.Bot, d draft, text string, kb *models.InlineKeyboardMarkup) int {
	if d.msg.id != 0 {
		out := h.out(b)
		err := out.TryEdit(ctx, d.chat, d.msg.id, text, kb)
		if err == nil {
			return d.msg.id
		}
		out.LogFailure(ctx, slog.LevelWarn, "edit telegram message", err)
		if tg.IsBlocked(err) {
			return 0
		}
	}
	return h.send(ctx, b, d.chat, text, kb)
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
		h.show(ctx, b, draft{chat: chatOf(cq), msg: message{id: messageOf(cq)}}, textDropped, nil)
	}
}

// onCancel handles /cancel: it drops the draft with the albums on their way to it
// and stops the operation, whatever of them there is.
func (h *handlers) onCancel(ctx context.Context, b *bot.Bot, u *models.Update) {
	chat := u.Message.Chat.ID
	arriving := h.on() && h.albums.drop(chat) // before the draft: one that has just ended is in it
	ended := h.dialogs.cancel(u.Message.From.ID)
	h.retire(ctx, b, chat, ended.msg)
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
		"inputs", len(t.draft.files), "in_bytes", res.InBytes, "out_bytes", len(res.Data),
	}
	level := slog.LevelInfo
	switch outcome {
	case toolsbot.OutcomeDone:
		if source := h.arrived.take(t.user); source != "" {
			attrs = append(attrs, "first_after_start_from", source)
		}
	case toolsbot.OutcomeFailed:
		level = slog.LevelError
	case toolsbot.OutcomeDownloadFailed, toolsbot.OutcomeNotSent, toolsbot.OutcomeDeliveryUnknown,
		toolsbot.OutcomeStillDirty, toolsbot.OutcomeVerifyFailed: // the last two are for us to look into
		if !tg.IsBlocked(err) {
			level = slog.LevelWarn
		}
	}
	if level != slog.LevelInfo {
		attrs = append(attrs, "err", err) // fixed words: platform/tg takes ids and paths out, the engine what it quotes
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
