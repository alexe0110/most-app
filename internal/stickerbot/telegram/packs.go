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

// packs answers /packs with the list of the user's packs.
func (h *handlers) packs(ctx context.Context, b *bot.Bot, upd *models.Update) {
	m := upd.Message
	u, ok := userOf(ctx, m.From)
	if !ok {
		return
	}
	h.showList(ctx, b, u, m.Chat.ID, 0)
}

func (h *handlers) onList(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, _ string) {
	h.out(b).Answer(ctx, q.ID)
	u, ok := userOf(ctx, &q.From)
	if !ok {
		return
	}
	chat, msg := where(q)
	h.showList(ctx, b, u, chat, msg)
}

func (h *handlers) showList(ctx context.Context, b *bot.Bot, u stickerbot.User, chat int64, msg int) {
	ps, err := h.Svc.Packs(ctx, u)
	switch {
	case err != nil:
		h.logFailure(ctx, "list packs", err)
		h.show(ctx, b, chat, msg, explain(err).text)
	case len(ps) == 0:
		h.show(ctx, b, chat, msg, textNoPacks)
	default:
		text := textPacks
		if len(ps) >= stickerbot.MaxListedPacks {
			text += fmt.Sprintf(textPacksMore, len(ps))
		}
		h.show(ctx, b, chat, msg, text, tg.WithKeyboard(packsKeyboard(ps, h.Svc.ShortTitle)))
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

// packAction runs a use case on the pack a button names and shows its result;
// a pack that is gone shows textPackGone with the way back to the list.
func (h *handlers) packAction(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, what string,
	run func(stickerbot.User) (string, *models.InlineKeyboardMarkup, error),
) {
	h.out(b).Answer(ctx, q.ID)
	u, ok := userOf(ctx, &q.From)
	if !ok {
		return
	}
	chat, msg := where(q)
	text, kb, err := run(u)
	if err != nil {
		h.logFailure(ctx, what, err)
		h.show(ctx, b, chat, msg, explain(err).text, tg.WithKeyboard(oneButton(btnToList, cbList)))
		return
	}
	h.show(ctx, b, chat, msg, text, tg.WithKeyboard(kb))
}

func (h *handlers) onPack(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, id string) {
	h.packAction(ctx, b, q, "open pack", func(u stickerbot.User) (string, *models.InlineKeyboardMarkup, error) {
		p, err := h.Svc.Pack(ctx, u, stickerbot.PackID(id))
		return h.packCard(p), packKeyboard(p), err
	})
}

func (h *handlers) onMakeCurrent(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, id string) {
	unlock, locked := h.st.lock(ctx, q.From.ID)
	if !locked {
		return
	}
	defer unlock()
	h.packAction(ctx, b, q, "make pack current", func(u stickerbot.User) (string, *models.InlineKeyboardMarkup, error) {
		p, err := h.Svc.MakeCurrent(ctx, u, stickerbot.PackID(id))
		if err == nil {
			h.st.titles.Delete(q.From.ID)
		}
		text := fmt.Sprintf(textMadeCur, h.Svc.ShortTitle(p.Title)) + "\n\n" + h.packCard(p)
		return text, packKeyboard(p), err
	})
}

func (h *handlers) onRemove(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, id string) {
	h.packAction(ctx, b, q, "ask to remove pack", func(u stickerbot.User) (string, *models.InlineKeyboardMarkup, error) {
		p, err := h.Svc.Pack(ctx, u, stickerbot.PackID(id))
		return fmt.Sprintf(textConfirmRm, h.Svc.ShortTitle(p.Title)), confirmRemoveKeyboard(p.ID), err
	})
}

func (h *handlers) onRemoveYes(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, id string) {
	h.packAction(ctx, b, q, "remove pack", func(u stickerbot.User) (string, *models.InlineKeyboardMarkup, error) {
		p, err := h.Svc.DeletePack(ctx, u, stickerbot.PackID(id))
		return fmt.Sprintf(textPackRm, h.Svc.ShortTitle(p.Title)), oneButton(btnToList, cbList), err
	})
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
		tok := h.st.askTitle(m.From.ID)
		h.out(b).Send(ctx, m.Chat.ID, textAskTitle, tg.WithKeyboard(titleCancelKeyboard(tok)))
		return
	}
	h.applyTitle(ctx, b, m.From, m.Chat.ID, title)
}

// setTitle takes the title the bot asked for.
func (h *handlers) setTitle(ctx context.Context, b *bot.Bot, m *models.Message) {
	h.applyTitle(ctx, b, m.From, m.Chat.ID, m.Text)
}

func (h *handlers) applyTitle(ctx context.Context, b *bot.Bot, from *models.User, chat int64, title string) {
	out := h.out(b)
	u, ok := userOf(ctx, from)
	if !ok {
		return
	}
	title, err := h.Svc.StartNewPack(ctx, u, title)
	switch {
	case errors.Is(err, stickerbot.ErrBadTitle):
		tok := h.st.askTitle(from.ID)
		out.Send(ctx, chat, textBadTitle, tg.WithKeyboard(titleCancelKeyboard(tok)))
	case err != nil:
		h.logFailure(ctx, "start new pack", err)
		out.Send(ctx, chat, explain(err).text)
	default:
		out.Send(ctx, chat, fmt.Sprintf(textTitleSet, title))
	}
}

func (h *handlers) onTitleCancel(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, rest string) {
	unlock, locked := h.st.lock(ctx, q.From.ID)
	if !locked {
		return
	}
	defer unlock()
	tok, ok := h.st.titles.Get(q.From.ID)
	if !ok || rest != ":"+tok {
		h.out(b).Answer(ctx, q.ID, tg.WithToast(textActionGone))
		return
	}
	h.out(b).Answer(ctx, q.ID)
	u, ok := userOf(ctx, &q.From)
	if !ok {
		return
	}
	chat, msg := where(q)
	if err := h.Svc.CancelNewPack(ctx, u); err != nil {
		h.logFailure(ctx, "cancel new pack", err)
		h.show(ctx, b, chat, msg, explain(err).text, tg.WithKeyboard(titleCancelKeyboard(tok)))
		return
	}
	h.st.titles.Delete(q.From.ID)
	h.show(ctx, b, chat, msg, textTitleCancel)
}
