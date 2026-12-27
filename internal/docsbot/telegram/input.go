package telegram

import (
	"context"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

// A user is asked to type one thing at a time: a new title or an expiry date
// (renames), the word that confirms the data deletion (confirms) or a feedback
// message (the desk's mode). Turning to anything else ends the step, so that a text
// sent later is not taken for its answer.

// endInput ends the step the user is in, if any. The prompt of a title or a date
// becomes the document's card again.
func (d *docs) endInput(ctx context.Context, b *bot.Bot, tgUser int64) {
	d.feedback.Drop(tgUser)
	d.confirms.Delete(tgUser)
	user, known := userID(ctx)
	if e, ok := d.renames.Take(tgUser); ok && known {
		d.restoreCard(ctx, b, user, e.at(), e.id)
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
// the prompt itself the handler draws what comes next, so the card stays out.
func (d *docs) endInputOnPress(ctx context.Context, b *bot.Bot, p press) {
	d.feedback.Drop(p.tgUser) // its only button, «Отмена», ends the mode too
	if !p.data.ofDeletePrompt() {
		d.confirms.Delete(p.tgUser)
	}
	if p.data.action != actRenameCancel {
		d.releaseRename(ctx, b, p)
	}
}

// ofDeletePrompt reports a button of the prompt that waits for the confirmation word:
// «Отмена», or the export it advises to make first (the settings' own has arguments).
func (c callbackData) ofDeletePrompt() bool {
	return c.action == actDeleteDataNo || (c.action == actExport && len(c.args) == 0)
}
