package telegram

import (
	"context"
	"fmt"
	"strings"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/fileop"
	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

// onFile takes a photo or a file sent on its own.
func (h *handlers) onFile(ctx context.Context, b *bot.Bot, u *models.Update) {
	var r received
	r.take(u.Message)
	user, chat := u.Message.From.ID, u.Message.Chat.ID
	h.answerReceived(ctx, b, user, chat, r, h.accept(user, chat, r))
}

// accept puts the images into the user's draft. It only decides: an album is
// marked by the decision before the answer to it is on its way.
func (h *handlers) accept(user, chat int64, r received) added {
	ops := h.Svc.Operations()
	together := ops.Has(toolsbot.OpPhotoPDF) // the only operation on several images
	switch n := len(r.images); {
	case n > 1 && !together:
		return added{refusal: textOneByOne}
	case n == 1 && len(actionsFor(r.images, ops)) == 0:
		return added{refusal: textNoActions}
	}
	return h.dialogs.add(user, chat, r.images, together)
}

// answerReceived shows what can be done with the draft. What is not taken is
// named; it changes nothing in the draft.
func (h *handlers) answerReceived(ctx context.Context, b *bot.Bot, user, chat int64, r received, res added) {
	if res.refusal != "" {
		h.send(ctx, b, chat, res.refusal)
		return
	}
	notes := refusals(r, res)
	if res.taken > 0 {
		h.present(ctx, b, user, res.draft, notes)
		return
	}
	if len(notes) == 0 {
		return // the same message once more
	}
	hint := textRefusedHint
	if h.dialogs.open(user) {
		hint = textDraftStays
	}
	h.send(ctx, b, chat, strings.Join(append(notes, hint), "\n\n"))
}

// refusals names what was not taken, a line for each reason.
func refusals(r received, res added) []string {
	single := len(r.images)+r.large+r.undecodable+r.foreign == 1
	var notes []string
	note := func(n int, format string, args ...any) {
		if n == 0 {
			return
		}
		lead := partNotTakenOne
		if !single {
			lead = fmt.Sprintf(partNotTakenMany, counted(n, unitFileOne, unitFileFew, unitFileMany))
		}
		notes = append(notes, fmt.Sprintf(format, append([]any{lead}, args...)...))
	}
	note(r.large, textNoteLarge, megabytes(tg.MaxFileBytes))
	note(r.undecodable, textNoteUndecodable)
	note(r.foreign, textNoteForeign)
	note(res.extra, textNoteExtra, pageLimit(fileop.MaxPhotos))
	note(res.tooMuch, textNoteTooMuch, megabytes(fileop.MaxPhotosBytes))
	return notes
}

// present sends the draft's actions as a new message, after notes, and takes the
// buttons off the one before it.
func (h *handlers) present(ctx context.Context, b *bot.Bot, user int64, d draft, notes []string) {
	text := strings.Join(append(notes, h.draftText(d)), "\n\n")
	msg := h.send(ctx, b, d.chat, text, tg.WithKeyboard(menuKeyboard(d, h.Svc.Operations())))
	h.shown(ctx, b, user, d, msg)
}

// shown records msg, 0 if none was sent, as the one with the buttons of d. The
// draft may have changed while msg was on its way: only the message of the latest
// change keeps its buttons.
func (h *handlers) shown(ctx context.Context, b *bot.Bot, user int64, d draft, msg int) {
	if msg == 0 {
		return
	}
	if dead := h.dialogs.shown(user, d.token, msg); dead != 0 {
		h.out(b).ClearKeyboard(ctx, d.chat, dead)
	}
}

// draftText says what the draft is and what can be added to it.
func (h *handlers) draftText(d draft) string {
	switch n := len(d.images); {
	case n >= fileop.MaxPhotos:
		return fmt.Sprintf(textDraftFull, pages(n), btnBuildPDF)
	case n > 1:
		return fmt.Sprintf(textDraftMany, pages(n), pageLimit(fileop.MaxPhotos), btnBuildPDF)
	case h.Svc.Operations().Has(toolsbot.OpPhotoPDF):
		return textDraftOne + " " + fmt.Sprintf(textDraftAdd, pageLimit(fileop.MaxPhotos))
	}
	return textDraftOne
}
