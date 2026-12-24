package telegram

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// What the buttons about the look of a sticker do: the end of cbStyle's data.
// None of them adds the sticker, and a choice names what is chosen, not what
// changes, so the button of a screen shown before is safe to press.
const (
	styleOpen      = "o" // show the choices
	styleBack      = "b" // to the preview
	styleAsk       = "t" // ask for the text
	styleNoText    = "x"
	styleContour   = "c"
	stylePlate     = "p"
	styleNoOutline = "0"
	styleThin      = "1"
	styleThick     = "2"
	styleReset     = "r"
)

func styleData(tok, action string) string { return cbStyle + tok + ":" + action }

// chosenStyle is s after a choice; ok is false if the action is not one.
func chosenStyle(s stickerbot.Style, action string) (next stickerbot.Style, ok bool) {
	switch action {
	case styleNoOutline:
		s.Outline = stickerbot.OutlineNone
	case styleThin:
		s.Outline = stickerbot.OutlineThin
	case styleThick:
		s.Outline = stickerbot.OutlineThick
	case styleContour:
		s.Lettering = stickerbot.LetteringContour
	case stylePlate:
		s.Lettering = stickerbot.LetteringPlate
	case styleNoText:
		s.Text = ""
	case styleReset:
		s = stickerbot.Style{}
	default:
		return s, false
	}
	return s.WithText(s.Text), true // the text an old button is about may be gone
}

// onStyle takes «🎨 Оформить» and the buttons of the screens it leads to.
func (h *handlers) onStyle(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, rest string) {
	tok, action, _ := strings.Cut(rest, ":")
	unlock, locked := h.st.lock(ctx, q.From.ID)
	if !locked {
		return
	}
	d, ok := h.st.peek(tok, q.From.ID)
	if _, titled := h.st.titles.Get(q.From.ID); ok && titled && action == styleAsk {
		unlock()
		h.out(b).Answer(ctx, q.ID, tg.WithToast(toastTitleFirst)) // the next text is the title
		return
	}
	render, left := false, 0
	if ok = ok && d.image; ok {
		render, left, ok = h.styleStep(ctx, b, tok, &d, action)
	}
	unlock()
	if !ok {
		h.staleButton(ctx, b, q, tok, true)
		return
	}
	h.answerSoon(ctx, b, q)
	h.dropMessage(ctx, b, d.chat, left)
	if render {
		h.makePreview(ctx, b, tok, d)
	}
}

// styleStep does what the button says, under the dialogue lock; render and left
// are as in toPreview. ok is false for a button that has nothing to act on now,
// one tapped twice among them. Those that only show a screen work on the screens
// next to theirs too: the last one may not have reached the user.
func (h *handlers) styleStep(ctx context.Context, b *bot.Bot, tok string, d *draft, action string) (render bool, left int, ok bool) {
	decorating := d.stage == stageStyle || d.stage == stageText
	switch next, choice := chosenStyle(d.style, action); {
	case action == styleOpen && (decorating || d.stage == stagePreview):
		left = h.showStyle(ctx, b, tok, d, stageStyle)
	case action == styleAsk && decorating:
		left = h.showStyle(ctx, b, tok, d, stageText)
	case action == styleBack && (decorating || d.stage == stagePreview):
		render, left = h.toPreview(ctx, b, tok, d)
	case choice && d.stage == stageStyle:
		d.style = next
		render, left = h.toPreview(ctx, b, tok, d)
	default:
		return false, 0, false
	}
	return render, left, true
}

// showStyle moves an image on to the choices of its look or, for stageText, to
// the question about its text. left is as in showDraftAs.
func (h *handlers) showStyle(ctx context.Context, b *bot.Bot, tok string, d *draft, to stage) (left int) {
	d.change()
	d.stage = to
	text, kb := styleCaption(*d), styleKeyboard(tok, *d)
	if to == stageText {
		text, kb = fmt.Sprintf(textAskText, textLimit()), textKeyboard(tok)
	}
	left = h.showDraft(ctx, b, d, text, kb)
	h.st.prompted(tok, *d)
	return left
}

// textTyped takes the text the bot asked for, under the dialogue lock. It returns
// the rest of the work, to run without the lock. A text that cannot be drawn
// leaves the question open.
func (h *handlers) textTyped(ctx context.Context, b *bot.Bot, tok string, d draft, typed string) (then func()) {
	text, err := h.Svc.StickerText(typed)
	if err != nil {
		h.logFailure(ctx, "sticker text", err)
		h.out(b).Send(ctx, d.chat, explain(err).text)
		return func() {}
	}
	d.style = d.style.WithText(text)
	h.goBelow(ctx, b, &d)
	render, left := h.toPreview(ctx, b, tok, &d)
	return func() {
		h.dropMessage(ctx, b, d.chat, left)
		if render {
			h.makePreview(ctx, b, tok, d)
		}
	}
}

// goBelow makes the draft's next screen a new message, below what the user has
// just typed.
func (h *handlers) goBelow(ctx context.Context, b *bot.Bot, d *draft) {
	switch {
	case d.photo != noPhoto:
		d.leavePhoto()
	case d.msg != 0:
		h.out(b).ClearKeyboard(ctx, d.chat, d.msg)
		d.msg = 0
	}
}

// styleCaption asks how to decorate the sticker. Without an outline to choose it
// tells how to get one.
func styleCaption(d draft) string {
	text := fmt.Sprintf(textStyle, d.emoji)
	if !d.cutOut {
		text += textStyleNoEdge
	}
	return text
}

// styleKeyboard offers what can be changed in the look: the outlines, if the
// picture has an edge for one, and the text.
func styleKeyboard(tok string, d draft) *models.InlineKeyboardMarkup {
	do := func(label, action string) models.InlineKeyboardButton { return button(label, styleData(tok, action)) }
	var rows [][]models.InlineKeyboardButton
	if d.cutOut {
		none, thin, thick := do(btnNoOutline, styleNoOutline), do(btnThinOutline, styleThin), do(btnThickOutline, styleThick)
		others := []models.InlineKeyboardButton{thin, thick}
		switch d.style.Outline {
		case stickerbot.OutlineThin:
			others = []models.InlineKeyboardButton{none, thick}
		case stickerbot.OutlineThick:
			others = []models.InlineKeyboardButton{none, thin}
		}
		rows = append(rows, others)
	}
	if d.style.Text == "" {
		rows = append(rows, []models.InlineKeyboardButton{do(btnAddText, styleAsk)})
	} else {
		lettering := do(btnPlate, stylePlate)
		if d.style.Lettering == stickerbot.LetteringPlate {
			lettering = do(btnContour, styleContour)
		}
		rows = append(rows,
			[]models.InlineKeyboardButton{do(btnNewText, styleAsk), do(btnNoText, styleNoText)},
			[]models.InlineKeyboardButton{lettering},
		)
	}
	if d.style != (stickerbot.Style{}) {
		rows = append(rows, []models.InlineKeyboardButton{do(btnNoStyle, styleReset)})
	}
	return keyboard(append(rows, []models.InlineKeyboardButton{do(btnBack, styleBack)})...)
}

// textKeyboard is under the question about the text and under what is wrong with
// the one the sticker has no room for.
func textKeyboard(tok string) *models.InlineKeyboardMarkup {
	return oneButton(btnBack, styleData(tok, styleOpen))
}

// maxMissingShown keeps the answer to a text in another alphabet short.
const maxMissingShown = 10

// missingText names the characters the font lacks, but for those nobody can see
// on their own: joiners, variation selectors, accents, control characters.
func missingText(missing []rune) string {
	var seen []string
	for _, r := range missing {
		if unicode.IsGraphic(r) && !unicode.IsMark(r) {
			seen = append(seen, string(r))
		}
	}
	switch more := len(seen) - maxMissingShown; {
	case len(seen) == 0:
		return textTextHidden
	case more > 0:
		return fmt.Sprintf(textTextMissingMore, strings.Join(seen[:maxMissingShown], ", "), more)
	}
	return fmt.Sprintf(textTextMissing, strings.Join(seen, ", "))
}
