package telegram

import (
	"context"
	"fmt"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

// The steps between the actions of a draft and an operation: the angle to rotate by
// and the pages to keep or to remove. Those of compressing are in compress.go.

// onStep moves the draft to another step in the message of the button.
func (h *handlers) onStep(ctx context.Context, b *bot.Bot, cq *models.CallbackQuery, token string, to next) {
	to.msg = message{id: messageOf(cq)}
	d, res := h.dialogs.turn(cq.From.ID, token, to)
	if h.refuseTap(ctx, b, cq, res) {
		return
	}
	h.out(b).Answer(ctx, cq.ID)
	h.redraw(ctx, b, cq.From.ID, d, "")
}

// onBack returns to the step before the one shown.
func (h *handlers) onBack(ctx context.Context, b *bot.Bot, cq *models.CallbackQuery, token string) {
	d, res := h.dialogs.peek(cq.From.ID, token)
	if h.refuseTap(ctx, b, cq, res) {
		return
	}
	h.onStep(ctx, b, cq, token, next{step: d.step.before()})
}

// redraw shows the step of the draft in its message, after note if there is one.
func (h *handlers) redraw(ctx context.Context, b *bot.Bot, user int64, d draft, note string) {
	text, kb := h.screen(d)
	if note != "" {
		text = note + "\n\n" + text
	}
	h.shown(ctx, b, user, d, message{id: h.show(ctx, b, d, text, kb)})
}

// onAskPages asks which pages to keep or to remove. The user has to know how many
// there are, so the first time the file is downloaded and its pages are counted.
func (h *handlers) onAskPages(ctx context.Context, b *bot.Bot, cq *models.CallbackQuery, token string, to step) {
	user := cq.From.ID
	d, res := h.dialogs.peek(user, token)
	if h.refuseTap(ctx, b, cq, res) {
		return
	}
	if d.files[0].pages > 0 {
		h.onStep(ctx, b, cq, token, next{step: to})
		return
	}
	work, cancel := context.WithTimeout(ctx, operationWait)
	defer cancel()
	d, res = h.dialogs.claim(user, token, messageOf(cq), cancel)
	if h.refuseTap(ctx, b, cq, res) {
		return
	}
	defer h.dialogs.end(user, d.token) // even if the count panics
	h.out(b).Answer(ctx, cq.ID)
	t := task{user: user, draft: d, action: action{op: toolsbot.OpPDFPages}, start: time.Now()}
	t.draft.msg = message{id: h.progress(ctx, b, d, textCounting)}

	n, err := h.Svc.PageCount(work, userKey(user), d.files[0].fileID)
	if err != nil {
		h.logOutcome(ctx, t, toolsbot.Result{}, err)
		h.report(ctx, b, t, message{}, err)
		return
	}
	h.showCount(ctx, b, t, n, to)
}

// showCount asks which of the n pages just counted to keep or to remove. With one page
// there is nothing to choose from: the other actions come back, and when there are none
// the draft is done with.
func (h *handlers) showCount(ctx context.Context, b *bot.Bot, t task, n int, to step) {
	after, note := next{phase: phaseOpen, step: to, msg: t.draft.msg, pages: n}, ""
	useless := false
	if n == 1 {
		after.step, note = stepMenu, textOnePage
		only, ops := t.draft.files[0], h.Svc.Operations()
		only.pages = n
		joinable := !t.draft.tried && together(ops, kindPDF)
		if useless = len(choicesFor([]source{only}, ops)) == 0 && !joinable; useless {
			after = next{phase: phaseDone}
		}
	}
	asked, ok := h.dialogs.settle(t.user, t.draft.token, after)
	switch {
	case !ok:
		h.show(ctx, b, t.draft, textNotAsking, nil)
	case useless:
		h.show(ctx, b, t.draft, textOnePage+" "+textSendLonger, nil)
	default:
		h.redraw(ctx, b, t.user, asked, note)
	}
}

// onText takes a text for the answer to the question of the draft, if one is asked.
func (h *handlers) onText(ctx context.Context, b *bot.Bot, u *models.Update) {
	user, chat := u.Message.From.ID, u.Message.Chat.ID
	d, open := h.dialogs.open(user)
	if !open || !d.step.asks() {
		h.send(ctx, b, chat, h.texts.unknown)
		return
	}
	a, wrong := answerTo(d, u.Message.Text)
	if wrong != "" {
		h.present(ctx, b, user, d, []string{wrong})
		return
	}
	if d.step == stepCustom && d.asksFormat() {
		h.askFormat(ctx, b, user, d, a.maxBytes)
		return
	}
	work, cancel := context.WithTimeout(ctx, operationWait)
	defer cancel()
	claimed, res := h.dialogs.claim(user, d.token, d.msg.id, cancel)
	switch res {
	case tapOK:
	case tapBusy:
		h.send(ctx, b, chat, textUserBusy)
		return
	default: // another message has answered or changed the draft
		h.send(ctx, b, chat, h.texts.unknown)
		return
	}
	defer h.dialogs.end(user, claimed.token) // even if the operation panics
	h.operate(ctx, work, b, task{user: user, draft: claimed, action: a, start: time.Now()})
}

// answerTo reads the text that answers the question of the draft; wrong says why it
// does not fit.
func answerTo(d draft, typed string) (a action, wrong string) {
	if d.step == stepCustom {
		return customSize(typed)
	}
	pages := toolsbot.PageSelection{Range: typed, Keep: d.step == stepKeep}
	return action{op: toolsbot.OpPDFPages, pages: pages}, selectionProblem(d, typed)
}

// progress says that the draft is worked on, with a button to stop. It takes the place
// of the message with the actions; a screen worth keeping and a question answered by a
// text stay and lose their buttons.
func (h *handlers) progress(ctx context.Context, b *bot.Bot, d draft, text string) int {
	if d.step.asks() || d.step == stepInfo {
		h.retire(ctx, b, d.chat, d.msg)
		d.msg = message{}
	}
	return h.show(ctx, b, d, text, oneButton(btnCancel, codeCancel, d.token))
}

// questionText asks for the pages and names how many there are.
func questionText(d draft) string {
	n := d.files[0].pages
	format := textAskKeep
	if d.step == stepDrop {
		format = textAskDrop
	}
	return fmt.Sprintf(format, pageExample(n), pages(n))
}

// pageExample is a selection that fits a PDF of n pages, more than one.
func pageExample(n int) string {
	switch {
	case n >= 5:
		return "1-3, 5"
	case n > 2:
		return "1, 3"
	}
	return "2"
}

// selectionProblem says why the typed pages do not fit the draft, "" when they do.
func selectionProblem(d draft, sel string) string {
	n := d.files[0].pages
	if convert.CheckPageSelection(sel, n, d.step == stepKeep) == nil {
		return ""
	}
	if _, err := convert.ParsePageRange(sel, n); err == nil {
		return textAllPages // they are fine, but nothing would be left
	}
	return fmt.Sprintf(textBadPages, pages(n))
}
