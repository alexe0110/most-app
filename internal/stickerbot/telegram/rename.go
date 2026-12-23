package telegram

import (
	"context"
	"errors"
	"fmt"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// onRename asks for a pack's new title. Like /newpack it ends the choice for an
// image, so that the next text has one meaning; a title kept by /newpack stays.
func (h *handlers) onRename(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, rest string) {
	unlock, locked := h.st.lock(ctx, q.From.ID)
	if !locked {
		return
	}
	defer unlock()
	h.onPackButton(ctx, b, q, rest, packAction{"start rename", func(u stickerbot.User, btn packButton) (string, *models.InlineKeyboardMarkup, error) {
		p, err := h.Svc.StartRename(ctx, u, btn.id)
		if err != nil {
			return "", nil, err
		}
		room, err := h.Svc.TitleRoom(ctx, u)
		if err != nil {
			return "", nil, err
		}
		h.st.discardImage(u.TgID)
		w := h.renameWait(p.Title, room, btn)
		return w.prompt, titleCancelKeyboard(h.st.askTitle(u.TgID, w)), nil
	}})
}

// renameWait is the wait for a new title of the pack now called title.
func (h *handlers) renameWait(title string, room stickerbot.TitleRoom, btn packButton) titleWait {
	prompt := h.attributed(fmt.Sprintf(textAskRename, title, titleLimit(room.Chars)), room)
	return titleWait{prompt: prompt, rename: btn, title: title, room: room}
}

// previewRename shows the title the pack would get for what the user typed; the
// bot waits for a title again if another one, or the same later, may work.
// The caller holds the dialogue lock.
func (h *handlers) previewRename(ctx context.Context, b *bot.Bot, m *models.Message, w titleWait) {
	u, ok := userOf(ctx, m.From)
	if !ok {
		return
	}
	pr, err := h.Svc.PreviewRename(ctx, u, w.rename.id, w.title, m.Text)
	var text string
	var kb *models.InlineKeyboardMarkup
	switch {
	case errors.Is(err, stickerbot.ErrBadTitle):
		if room, err := h.Svc.TitleRoom(ctx, u); err != nil {
			h.logFailure(ctx, "room for a title", err)
		} else { // the plan may have changed since the prompt
			w = h.renameWait(w.title, room, w.rename)
		}
		text, kb = fmt.Sprintf(textBadTitle, titleLimit(w.room.Chars)), titleCancelKeyboard(h.st.askTitle(u.TgID, w))
	case err != nil:
		h.logFailure(ctx, "preview rename", err)
		p := explain(err)
		text, kb = p.text, packFailKeyboard(w.rename, err)
		if p.retry {
			kb = titleCancelKeyboard(h.st.askTitle(u.TgID, w))
		}
	default:
		text, kb = h.renameText(pr), renameKeyboard(h.st.putRename(u.TgID, pr, w.rename.from))
	}
	h.out(b).Send(ctx, m.Chat.ID, text, tg.WithKeyboard(kb))
}

func (h *handlers) renameText(pr stickerbot.RenamePreview) string {
	return h.attributed(fmt.Sprintf(textRenamePreview, pr.Title, pr.Old), pr.Room)
}

// attributed adds to a text about a title how the free plan ends it.
func (h *handlers) attributed(text string, room stickerbot.TitleRoom) string {
	if room.Attributed {
		text += fmt.Sprintf(textTitleFree, h.Svc.BotUsername())
	}
	return text
}

// takeRename answers the button of a rename preview and takes its draft; false
// if the button is old, already used or another user's.
func (h *handlers) takeRename(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, tok string) (renameDraft, bool) {
	unlock, locked := h.st.lock(ctx, q.From.ID)
	if !locked {
		return renameDraft{}, false
	}
	defer unlock()
	d, ok := h.st.takeRename(tok, q.From.ID)
	if !ok {
		h.out(b).Answer(ctx, q.ID, tg.WithToast(textActionGone))
		return renameDraft{}, false
	}
	h.out(b).Answer(ctx, q.ID)
	return d, true
}

func (h *handlers) onRenameCancel(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, tok string) {
	d, ok := h.takeRename(ctx, b, q, tok)
	if !ok {
		return
	}
	u, ok := userOf(ctx, &q.From)
	if !ok {
		return
	}
	chat, msg := where(q)
	text, kb := h.cardScreen(ctx, u, packButton{d.want.Pack, d.from})
	h.show(ctx, b, chat, msg, text, tg.WithKeyboard(kb))
}

// onRenameSave renames the pack as previewed and shows its card.
func (h *handlers) onRenameSave(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, tok string) {
	d, ok := h.takeRename(ctx, b, q, tok)
	if !ok {
		return
	}
	u, ok := userOf(ctx, &q.From)
	if !ok {
		return
	}
	res, err := h.Svc.Rename(ctx, u, d.want)
	switch {
	case err != nil:
		h.logFailure(ctx, "rename pack", err)
		h.failRename(ctx, b, q, d, err)
	case res.Again != nil:
		h.offerAgain(ctx, b, q, d, *res.Again)
	default:
		chat, msg := where(q)
		text := fmt.Sprintf(textRenamed, res.Pack.Title) + "\n\n" + h.packCard(res.Pack)
		h.show(ctx, b, chat, msg, text, tg.WithKeyboard(packKeyboard(res.Pack, d.from)))
	}
}

// failRename tells why a rename failed. If the user has not moved on, the same
// buttons come back when repeating may work, and a refused title is asked anew.
func (h *handlers) failRename(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, d renameDraft, err error) {
	unlock, restore := h.lockRestore(ctx, d, q.From.ID)
	defer unlock()
	p, btn := explain(err), packButton{d.want.Pack, d.from}
	text, kb := p.text, packFailKeyboard(btn, err)
	switch {
	case !restore:
	case p.retry:
		h.st.renames.Set(q.From.ID, d)
		kb = renameKeyboard(d.tok)
	case errors.Is(err, stickerbot.ErrTitleRejected) && h.canAskTitle(q.From.ID):
		text += textAnotherTitle
		kb = titleCancelKeyboard(h.st.askTitle(q.From.ID, h.renameWait(d.want.Old, d.room, btn)))
	}
	chat, msg := where(q)
	h.show(ctx, b, chat, msg, text, tg.WithKeyboard(kb))
}

// canAskTitle reports whether the bot may ask for a title by itself: the user's
// next text must not be for a newer title request, an image or an album waiting
// for its emoji, or support.
func (h *handlers) canAskTitle(user int64) bool {
	_, asked := h.st.titles.Get(user)
	_, image := h.st.last.Get(user)
	_, album := h.st.typedAlbum(user)
	return !asked && !image && !album && !h.feedback.Active(user)
}

// offerAgain shows the title the plan now gives, under a new token: a preview
// with the old title left in the chat must not save this one.
func (h *handlers) offerAgain(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, d renameDraft, pr stickerbot.RenamePreview) {
	unlock, restore := h.lockRestore(ctx, d, q.From.ID)
	defer unlock()
	text, kb := textRenameStale, toPackKeyboard(packButton{d.want.Pack, d.from})
	if restore {
		text, kb = textRenameAgain+h.renameText(pr), renameKeyboard(h.st.putRename(q.From.ID, pr, d.from))
	}
	chat, msg := where(q)
	h.show(ctx, b, chat, msg, text, tg.WithKeyboard(kb))
}

// lockRestore takes the dialogue lock to bring a rename back and reports whether
// it may be. The update may have expired in the use case, so the wait has its own
// budget; without the lock there is nothing to restore.
func (h *handlers) lockRestore(ctx context.Context, d renameDraft, user int64) (unlock func(), restore bool) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), replyBudget)
	defer cancel()
	unlock, locked := h.st.lock(ctx, user)
	if !locked {
		return func() {}, false
	}
	return unlock, h.st.canRestoreRename(d.tok, user)
}
