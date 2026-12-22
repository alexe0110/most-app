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
		h.st.discardImage(u.TgID)
		prompt := fmt.Sprintf(textAskRename, p.Title)
		tok := h.st.askTitle(u.TgID, titleWait{prompt: prompt, rename: btn})
		return prompt, titleCancelKeyboard(tok), nil
	}})
}

// previewRename shows the title the pack would get for what the user typed.
// The caller holds the dialogue lock.
func (h *handlers) previewRename(ctx context.Context, b *bot.Bot, m *models.Message, w titleWait) {
	u, ok := userOf(ctx, m.From)
	if !ok {
		return
	}
	pr, err := h.Svc.PreviewRename(ctx, u, w.rename.id, m.Text)
	var text string
	var kb *models.InlineKeyboardMarkup
	switch {
	case errors.Is(err, stickerbot.ErrBadTitle):
		text, kb = textBadTitle, titleCancelKeyboard(h.st.askTitle(u.TgID, w))
	case err != nil:
		h.logFailure(ctx, "preview rename", err)
		text, kb = explain(err).text, packFailKeyboard(w.rename, err)
	default:
		text, kb = h.renameText(pr), renameKeyboard(h.st.putRename(u.TgID, pr.Rename, w.rename.from))
	}
	h.out(b).Send(ctx, m.Chat.ID, text, tg.WithKeyboard(kb))
}

func (h *handlers) renameText(pr stickerbot.RenamePreview) string {
	text := fmt.Sprintf(textRenamePreview, pr.Title, pr.Old)
	if pr.Attributed {
		text += fmt.Sprintf(textRenameFree, h.Svc.BotUsername())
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

// failRename tells why a rename failed; the same buttons come back if
// repeating may work and the user has not moved on.
func (h *handlers) failRename(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, d renameDraft, err error) {
	unlock, restore := h.lockRestore(ctx, d, q.From.ID)
	defer unlock()
	p := explain(err)
	kb := packFailKeyboard(packButton{d.want.Pack, d.from}, err)
	if p.retry && restore {
		h.st.renames.Set(q.From.ID, d)
		kb = renameKeyboard(d.tok)
	}
	chat, msg := where(q)
	h.show(ctx, b, chat, msg, p.text, tg.WithKeyboard(kb))
}

// offerAgain shows the title the plan now gives, under a new token: a preview
// with the old title left in the chat must not save this one.
func (h *handlers) offerAgain(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, d renameDraft, pr stickerbot.RenamePreview) {
	unlock, restore := h.lockRestore(ctx, d, q.From.ID)
	defer unlock()
	text, kb := textRenameStale, toPackKeyboard(packButton{d.want.Pack, d.from})
	if restore {
		text, kb = textRenameAgain+h.renameText(pr), renameKeyboard(h.st.putRename(q.From.ID, pr.Rename, d.from))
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
