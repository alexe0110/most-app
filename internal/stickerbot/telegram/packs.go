package telegram

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// packs answers /packs with the first page of the user's sticker packs.
func (h *handlers) packs(ctx context.Context, b *bot.Bot, upd *models.Update) {
	m := upd.Message
	u, ok := userOf(ctx, m.From)
	if !ok {
		return
	}
	text, kb := h.listScreen(ctx, u, firstPage())
	h.show(ctx, b, m.Chat.ID, 0, text, tg.WithKeyboard(kb))
}

func (h *handlers) onList(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, rest string) {
	at, ok := parseListPage(rest)
	if !ok {
		h.out(b).Answer(ctx, q.ID, tg.WithToast(textActionGone))
		return
	}
	h.out(b).Answer(ctx, q.ID)
	u, ok := userOf(ctx, &q.From)
	if !ok {
		return
	}
	chat, msg := where(q)
	text, kb := h.listScreen(ctx, u, at)
	h.show(ctx, b, chat, msg, text, tg.WithKeyboard(kb))
}

// listScreen is a page of /packs; the keyboard is nil if it has no buttons.
func (h *handlers) listScreen(ctx context.Context, u stickerbot.User, at listPage) (string, *models.InlineKeyboardMarkup) {
	page, err := h.Svc.PackPage(ctx, u, at.kind, at.number)
	if err != nil {
		h.logFailure(ctx, "list packs", err)
		return explain(err).text, toListKeyboard(at)
	}
	if page.Empty() && !page.OtherKind {
		return textNoPacks, nil
	}
	return listText(page), packsKeyboard(page, h.Svc.ShortTitle)
}

func listText(page stickerbot.PackPage) string {
	switch mosaics := page.Kind == stickerbot.KindMosaic; {
	case mosaics && page.Empty():
		return textNoMosaics
	case mosaics:
		return textMosaics
	case page.Empty():
		return textNoStickers
	case page.Current == nil:
		return textPacksNoCur
	default:
		return textPacks
	}
}

// packCard is the text of one pack's card.
func (h *handlers) packCard(p stickerbot.Pack) string {
	details := fmt.Sprintf(textPackCount, p.Count, stickerbot.MaxPackStickers)
	if p.Kind == stickerbot.KindMosaic {
		details = fmt.Sprintf(textPackEmoji, p.Grid, p.Count)
	}
	if p.Current {
		details += textPackCur
	}
	return fmt.Sprintf(textPack, h.Svc.ShortTitle(p.Title), details)
}

// packAction is what a pack's button does.
type packAction struct {
	what string // for the log
	run  func(stickerbot.User, packButton) (string, *models.InlineKeyboardMarkup, error)
}

// onPackButton runs the action on the pack that rest names and shows its
// result; a pack that is gone shows textPackGone with the way back to the list.
func (h *handlers) onPackButton(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, rest string, a packAction) {
	p, ok := parsePackButton(rest)
	if !ok {
		h.out(b).Answer(ctx, q.ID, tg.WithToast(textActionGone))
		return
	}
	h.out(b).Answer(ctx, q.ID)
	u, ok := userOf(ctx, &q.From)
	if !ok {
		return
	}
	chat, msg := where(q)
	text, kb, err := a.run(u, p)
	if err != nil {
		h.logFailure(ctx, a.what, err)
		h.show(ctx, b, chat, msg, explain(err).text, tg.WithKeyboard(toListKeyboard(p.from)))
		return
	}
	h.show(ctx, b, chat, msg, text, tg.WithKeyboard(kb))
}

func (h *handlers) onPack(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, rest string) {
	h.onPackButton(ctx, b, q, rest, packAction{"open pack", func(u stickerbot.User, btn packButton) (string, *models.InlineKeyboardMarkup, error) {
		p, err := h.Svc.Pack(ctx, u, btn.id)
		return h.packCard(p), packKeyboard(p, btn.from), err
	}})
}

// cardScreen is a pack's card, or why there is none with the way to the list.
func (h *handlers) cardScreen(ctx context.Context, u stickerbot.User, btn packButton) (string, *models.InlineKeyboardMarkup) {
	p, err := h.Svc.Pack(ctx, u, btn.id)
	if err != nil {
		h.logFailure(ctx, "open pack", err)
		return explain(err).text, packFailKeyboard(btn, err)
	}
	return h.packCard(p), packKeyboard(p, btn.from)
}

func (h *handlers) onMakeCurrent(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, rest string) {
	unlock, locked := h.st.lock(ctx, q.From.ID)
	if !locked {
		return
	}
	defer unlock()
	h.onPackButton(ctx, b, q, rest, packAction{"make pack current", func(u stickerbot.User, btn packButton) (string, *models.InlineKeyboardMarkup, error) {
		p, err := h.Svc.MakeCurrent(ctx, u, btn.id)
		if err == nil {
			// A title for a rename is still wanted: that has nothing to do with
			// where stickers go.
			h.st.titles.TakeIf(q.From.ID, func(w titleWait) bool { return w.rename.id == "" })
		}
		text := fmt.Sprintf(textMadeCur, h.Svc.ShortTitle(p.Title)) + "\n\n" + h.packCard(p)
		return text, packKeyboard(p, btn.from), err
	}})
}

func (h *handlers) onRemove(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, rest string) {
	h.onPackButton(ctx, b, q, rest, packAction{"ask to remove pack", func(u stickerbot.User, btn packButton) (string, *models.InlineKeyboardMarkup, error) {
		p, err := h.Svc.Pack(ctx, u, btn.id)
		return fmt.Sprintf(textConfirmRm, h.Svc.ShortTitle(p.Title)), confirmRemoveKeyboard(p.ID, btn.from), err
	}})
}

func (h *handlers) onRemoveYes(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, rest string) {
	h.onPackButton(ctx, b, q, rest, packAction{"remove pack", func(u stickerbot.User, btn packButton) (string, *models.InlineKeyboardMarkup, error) {
		p, err := h.Svc.DeletePack(ctx, u, btn.id)
		return fmt.Sprintf(textPackRm, h.Svc.ShortTitle(p.Title)), toListKeyboard(btn.from), err
	}})
}

// newPack is /newpack [title]: the next sticker starts a pack with the title.
// Without a title the bot asks for one.
func (h *handlers) newPack(ctx context.Context, b *bot.Bot, upd *models.Update) {
	m := upd.Message
	if m.From == nil {
		return
	}
	unlock, locked := h.st.lock(ctx, m.From.ID)
	if !locked {
		return
	}
	defer unlock()
	h.st.discardImage(m.From.ID)
	h.st.titles.Delete(m.From.ID)
	title := ""
	if i := strings.IndexFunc(m.Text, unicode.IsSpace); i > 0 {
		title = strings.TrimSpace(m.Text[i:])
	}
	if title == "" {
		h.askNewTitle(ctx, b, m.From, m.Chat.ID, false)
		return
	}
	h.applyTitle(ctx, b, m.From, m.Chat.ID, title)
}

// setTitle takes the title the bot asked for: a pack's new one or the next pack's.
func (h *handlers) setTitle(ctx context.Context, b *bot.Bot, m *models.Message, w titleWait) {
	if w.rename.id != "" {
		h.previewRename(ctx, b, m, w)
		return
	}
	h.applyTitle(ctx, b, m.From, m.Chat.ID, m.Text)
}

// askNewTitle asks for the next pack's title, after one that will not do too. The
// room for it depends on the plan, so without it there is nothing to ask.
func (h *handlers) askNewTitle(ctx context.Context, b *bot.Bot, from *models.User, chat int64, again bool) {
	u, ok := userOf(ctx, from)
	if !ok {
		return
	}
	room, err := h.Svc.TitleRoom(ctx, u)
	if err != nil {
		h.logFailure(ctx, "room for a title", err)
		h.out(b).Send(ctx, chat, explain(err).text)
		return
	}
	prompt := h.attributed(fmt.Sprintf(textAskTitle, titleLimit(room.Chars)), room)
	tok := h.st.askTitle(from.ID, titleWait{prompt: prompt, room: room})
	if again {
		prompt = fmt.Sprintf(textBadTitle, titleLimit(room.Chars))
	}
	h.out(b).Send(ctx, chat, prompt, tg.WithKeyboard(titleCancelKeyboard(tok)))
}

func (h *handlers) applyTitle(ctx context.Context, b *bot.Bot, from *models.User, chat int64, title string) {
	out := h.out(b)
	u, ok := userOf(ctx, from)
	if !ok {
		return
	}
	next, err := h.Svc.StartNewPack(ctx, u, title)
	switch {
	case errors.Is(err, stickerbot.ErrBadTitle):
		h.askNewTitle(ctx, b, from, chat, true)
	case err != nil:
		h.logFailure(ctx, "start new pack", err)
		out.Send(ctx, chat, explain(err).text)
	default:
		out.Send(ctx, chat, h.attributed(fmt.Sprintf(textTitleSet, next.Title), next.Room))
	}
}

// onTitleCancel ends the title wait its button belongs to. Only the wait for a
// new pack's title clears the pending one: a rename has nothing to do with it.
func (h *handlers) onTitleCancel(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, rest string) {
	unlock, locked := h.st.lock(ctx, q.From.ID)
	if !locked {
		return
	}
	defer unlock()
	w, ok := h.st.titles.Get(q.From.ID)
	if !ok || rest != ":"+w.tok {
		h.out(b).Answer(ctx, q.ID, tg.WithToast(textActionGone))
		return
	}
	h.out(b).Answer(ctx, q.ID)
	u, ok := userOf(ctx, &q.From)
	if !ok {
		return
	}
	chat, msg := where(q)
	if w.rename.id != "" {
		h.st.titles.Delete(q.From.ID)
		text, kb := h.cardScreen(ctx, u, w.rename)
		h.show(ctx, b, chat, msg, text, tg.WithKeyboard(kb))
		return
	}
	if err := h.Svc.CancelNewPack(ctx, u); err != nil {
		h.logFailure(ctx, "cancel new pack", err)
		h.show(ctx, b, chat, msg, explain(err).text, tg.WithKeyboard(titleCancelKeyboard(w.tok)))
		return
	}
	h.st.titles.Delete(q.From.ID)
	h.show(ctx, b, chat, msg, textTitleCancel)
}
