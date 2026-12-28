package telegram

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/emoji"
	"github.com/alexe0110/most-app/internal/platform/fileop"
	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

// onFile takes a photo or a file sent on its own.
func (h *handlers) onFile(ctx context.Context, b *bot.Bot, u *models.Update) {
	var r received
	r.take(u.Message, h.Svc.Operations())
	user, chat := u.Message.From.ID, u.Message.Chat.ID
	h.answerReceived(ctx, b, user, chat, r, h.accept(user, chat, r, false))
}

// accept puts the files into the user's draft: those of one kind, the first there is.
// late: the rest of their album is there already. It only decides: an album is marked
// by the decision before the answer to it is on its way.
func (h *handlers) accept(user, chat int64, r received, late bool) added {
	ops := h.Svc.Operations()
	var in batch
	others := 0
	for k, files := range r.files {
		switch {
		case len(files) == 0:
		case in.files == nil:
			in = batch{files: files, together: together(ops, kind(k)), late: late}
		default:
			others += len(files)
		}
	}
	switch n := len(in.files); {
	case n == 0:
		return added{}
	case n > 1 && !in.together:
		return added{refusal: textOneByOne}
	case n == 1 && !in.together && len(choicesFor(in.files, ops)) == 0:
		return added{refusal: noActionsText(in.files[0], ops)}
	}
	res := h.dialogs.add(user, chat, in)
	res.otherKind += others
	return res
}

// answerReceived shows what can be done with the draft. What is not taken is
// named; it changes nothing in the draft.
func (h *handlers) answerReceived(ctx context.Context, b *bot.Bot, user, chat int64, r received, res added) {
	if res.refusal != "" {
		h.send(ctx, b, chat, res.refusal)
		return
	}
	notes := h.refusals(r, res)
	if res.taken > 0 {
		h.present(ctx, b, user, res.draft, notes)
		return
	}
	if len(notes) == 0 {
		return // the same message once more
	}
	hint := textRefusedHint
	if _, open := h.dialogs.open(user); open {
		hint = textDraftStays
	}
	h.send(ctx, b, chat, strings.Join(append(notes, hint), "\n\n"))
}

// refusals names what was not taken, a line for each reason.
func (h *handlers) refusals(r received, res added) []string {
	single := r.count() == 1
	var notes []string
	note := func(n int, format string, args ...any) {
		if n == 0 {
			return
		}
		lead := partNotTakenOne
		if !single {
			lead = fmt.Sprintf(partNotTakenMany, files(n))
		}
		notes = append(notes, fmt.Sprintf(format, append([]any{lead}, args...)...))
	}
	note(r.large, textNoteLarge, megabytes(tg.MaxFileBytes))
	note(r.undecodable, textNoteUndecodable)
	note(r.foreign, textNoteForeign, takenTypes(h.Svc.Operations()))
	note(res.otherKind, textNoteOtherKind)
	if len(r.files[kindImage]) > 0 {
		note(res.extra, textNoteExtra, pageLimit(maxDraftFiles))
	} else {
		note(res.extra, textNoteExtraPDF, fileLimit())
	}
	note(res.tooMuch, textNoteTooMuch, megabytes(fileop.MaxPhotosBytes))
	return notes
}

// present sends what the draft is at as a new message, after notes, and takes the
// buttons off the one before it.
func (h *handlers) present(ctx context.Context, b *bot.Bot, user int64, d draft, notes []string) {
	text, kb := h.screen(d)
	msg := h.send(ctx, b, d.chat, strings.Join(append(notes, text), "\n\n"), kb)
	h.shown(ctx, b, user, d, message{id: msg})
}

// shown records msg, if one was sent, as the one with the buttons of d. The draft may
// have changed while msg was on its way: only the message of the latest change keeps
// its buttons.
func (h *handlers) shown(ctx context.Context, b *bot.Bot, user int64, d draft, msg message) {
	if msg.id != 0 {
		h.retire(ctx, b, d.chat, h.dialogs.shown(user, d.token, msg))
	}
}

// retire takes the dead buttons off msg, if there is one. A file keeps the way to
// Most Files, which needs no draft.
func (h *handlers) retire(ctx context.Context, b *bot.Bot, chat int64, msg message) {
	switch {
	case msg.id == 0:
	case msg.file:
		h.out(b).SetKeyboard(ctx, chat, msg.id, h.resultKeyboard(""))
	default:
		h.out(b).ClearKeyboard(ctx, chat, msg.id)
	}
}

// screen is the text and the buttons of an open draft at its step. stepInfo is not
// here: its screen is made of what an operation has found.
func (h *handlers) screen(d draft) (string, *models.InlineKeyboardMarkup) {
	switch d.step {
	case stepRotate:
		return textAskRotate, rotateKeyboard(d.token)
	case stepKeep, stepDrop:
		return questionText(d), backKeyboard(d.token)
	case stepSize:
		return fmt.Sprintf(textAskSize, d.files[0].facts()), sizeKeyboard(d)
	case stepCustom:
		return fmt.Sprintf(textAskCustom, kilobytes(minCompressKB), kilobytes(maxCompressKB), strconv.Itoa(exampleCompressKB)), backKeyboard(d.token)
	case stepFormat:
		return fmt.Sprintf(textAskFormat, targetSize(d.limit)), formatKeyboard(d.token)
	}
	ops := h.Svc.Operations()
	return draftText(d, ops), menuKeyboard(d, ops)
}

// draftText says what the draft is and what can be added to it: nothing once an attempt
// on it has ended.
func draftText(d draft, ops toolsbot.Operations) string {
	first := d.files[0]
	pdf, joined := first.kind == kindPDF, !d.tried && together(ops, first.kind)
	icon := emoji.File
	if first.kind == kindImage {
		icon = emoji.Photos
	}
	switch {
	case len(d.files) > 1:
		return batchText(icon, first.kind, len(d.files), d.tried)
	case pdf && joined && len(choicesFor(d.files, ops)) == 0: // merging is all there is, and one file is not enough
		return fmt.Sprintf(textDraftMergeOnly, icon.Tag(), first.facts(), fileLimit())
	}
	text := fmt.Sprintf(textDraftOne, icon.Tag(), withKind(first.kind), first.facts())
	switch {
	case pdf && joined:
		text += "\n\n" + fmt.Sprintf(textDraftAddPDF, fileLimit())
	case joined:
		text += "\n\n" + fmt.Sprintf(textDraftAdd, pageLimit(maxDraftFiles))
	}
	if first.kind == kindImage && first.typ == "" && readsMetadata(ops) {
		text += "\n\n" + textCompressedPhoto
	}
	return text
}

// batchText is about n files of the kind that become one PDF.
func batchText(icon emoji.Icon, k kind, n int, tried bool) string {
	full := n >= maxDraftFiles
	switch {
	case k == kindPDF && tried:
		return fmt.Sprintf(textDraftAgainPDF, icon.Tag(), files(n), btnMerge)
	case tried:
		return fmt.Sprintf(textDraftAgain, icon.Tag(), pages(n), btnBuildPDF)
	case k == kindPDF && full:
		return fmt.Sprintf(textDraftFullPDF, icon.Tag(), files(n), btnMerge)
	case k == kindPDF:
		return fmt.Sprintf(textDraftManyPDF, icon.Tag(), files(n), fileLimit(), btnMerge)
	case full:
		return fmt.Sprintf(textDraftFull, icon.Tag(), pages(n), btnBuildPDF)
	}
	return fmt.Sprintf(textDraftMany, icon.Tag(), pages(n), pageLimit(maxDraftFiles), btnBuildPDF)
}

// withKind names a file of the kind after «что сделать с».
func withKind(k kind) string {
	switch k {
	case kindImage:
		return partWithPhoto
	case kindPDF:
		return partWithPDF
	}
	return partWithFile
}

// noActionsText answers a single file of a known type when no allowed operation can
// change it.
func noActionsText(f source, ops toolsbot.Operations) string {
	if f.kind == kindImage && f.typ == "" && readsMetadata(ops) {
		return textCompressedPhoto
	}
	return textNoActions
}
