package telegram

import (
	"context"
	"log/slog"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// A user is asked to type one thing at a time: a new title, an expiry date or the
// name of an album's PDF (renames), the word that confirms the data deletion
// (confirms) or a feedback message (the desk's mode). Turning to anything else ends the
// step, so that a text sent later is not taken for its answer.

// ask arms the prompt e and shows text in its message, with «Отмена» under it. The
// answer is the next text message of the user.
func (d *docs) ask(ctx context.Context, b *bot.Bot, tgUser int64, e renameEntry, text string) {
	d.renames.Set(tgUser, e)
	d.out(b).Edit(ctx, e.chat, e.msg, text, promptCancelKeyboard(e))
}

// dropAnswer removes the message the user has answered a prompt with, so that the chat
// stays clean. Cosmetic: a failure (too old, no right) is no reason to refuse the answer.
func (d *docs) dropAnswer(ctx context.Context, b *bot.Bot, m *models.Message) {
	out := d.out(b)
	out.LogFailure(ctx, slog.LevelWarn, "delete user message", out.TryDelete(ctx, m.Chat.ID, m.ID))
}

// restoreCovered gives the message of a prompt back what the prompt has covered: the
// document's card, or the choice about an album unless its PDF is being made already.
func (d *docs) restoreCovered(ctx context.Context, b *bot.Bot, user docsbot.UserID, tgUser int64, e renameEntry) {
	if e.album != "" {
		d.restoreChoice(ctx, b, user, tgUser, e)
		return
	}
	d.restoreCard(ctx, b, user, e.at(), e.id)
}

// endInput ends the step the user is in, if any. A prompt gives way to what it has
// covered.
func (d *docs) endInput(ctx context.Context, b *bot.Bot, tgUser int64) {
	d.feedback.Drop(tgUser)
	d.confirms.Delete(tgUser)
	user, known := userID(ctx)
	if e, ok := d.renames.Take(tgUser); ok && known {
		d.restoreCovered(ctx, b, user, tgUser, e)
	}
}

// endingInput is the middleware of what begins another task whatever its handler
// does: a command, a button of the album PDF.
func (d *docs) endingInput(h bot.HandlerFunc) bot.HandlerFunc {
	return func(ctx context.Context, b *bot.Bot, u *models.Update) {
		switch {
		case u.Message != nil && u.Message.From != nil:
			d.endInput(ctx, b, u.Message.From.ID)
		case u.CallbackQuery != nil:
			d.endInput(ctx, b, u.CallbackQuery.From.ID)
		}
		h(ctx, b, u)
	}
}

// endInputOnPress is endInput for a button of the docs feature. The buttons of a
// step do not end it: its own handler does, or the step goes on. On the message of
// the prompt itself the handler draws what comes next, so nothing is restored there.
func (d *docs) endInputOnPress(ctx context.Context, b *bot.Bot, p press) {
	d.feedback.Drop(p.tgUser) // its only button, «Отмена», ends the mode too
	if !p.data.ofDeletePrompt() {
		d.confirms.Delete(p.tgUser)
	}
	if p.data.action != actRenameCancel && p.data.action != actPDFNameCancel {
		d.releaseRename(ctx, b, p)
	}
}

// ofDeletePrompt reports a button of the prompt that waits for the confirmation word:
// «Отмена», or the export it advises to make first (the settings' own has arguments).
func (c callbackData) ofDeletePrompt() bool {
	return c.action == actDeleteDataNo || (c.action == actExport && len(c.args) == 0)
}
