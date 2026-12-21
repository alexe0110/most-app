package feedback

import (
	"context"
	"errors"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/tg"
)

// OwnsReply matches a reply in the support chat. Only such a reply can be an
// answer to a user: being said in that chat is what makes its sender staff.
// Whether it is an answer depends on the message it replies to (Reply). The bot
// registers it before any handler that could take the message as its own.
func (d *Desk) OwnsReply(u *models.Update) bool {
	m := u.Message
	return d.Enabled() && m != nil && m.Chat.ID == d.chat && m.ReplyToMessage != nil
}

// Reply sends a staff reply that OwnsReply matched to the user who wrote the
// message it answers, as a copy (never a forward, so no staff account shows),
// and tells the staff how it went. Resolution only reads the bot's Store, so it
// finds only this bot's requests and never recreates a deleted user.
//
// A reply to anything else is not an answer. In a private support chat its
// owner is also an ordinary user of the bot: Reply returns ordinary, and the bot
// handles the message as it would any other. In a group it says "not found" only
// to a reply to this bot's own message, and stays silent otherwise: the staff
// talking among themselves, or to another bot sharing the chat.
func (d *Desk) Reply(ctx context.Context, b *bot.Bot, u *models.Update) (ordinary bool) {
	m := u.Message
	if sentByBot(m) {
		return false
	}
	tgUser, err := d.store.Author(ctx, m.Chat.ID, m.ReplyToMessage.ID)
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			d.log.ErrorContext(ctx, "feedback author", "err", err)
		}
		switch {
		case m.Chat.Type == models.ChatTypePrivate:
			return true
		case errors.Is(err, ErrNotFound) && repliesToBot(b, m):
			// The staff answered one of our messages that no user stands behind (an
			// old request, or the link was purged): say so instead of staying silent.
			d.out(b).Send(ctx, m.Chat.ID, d.texts.NotFound)
		}
		return false
	}

	out := d.out(b)
	status := d.texts.Delivered
	if err := d.deliverAnswer(ctx, out, tgUser, m); err != nil {
		status = d.texts.NotDelivered
		if tg.IsBlocked(err) {
			status = d.texts.Blocked
		} else {
			d.log.WarnContext(ctx, "deliver feedback answer", "err", err)
		}
	}
	out.Send(ctx, m.Chat.ID, status)
	return false
}

// sentByBot reports a message a bot wrote: no staff member stands behind it. A
// message sent on behalf of a chat (an anonymous admin, a member's channel)
// carries a placeholder bot as its sender but is a person's, so it stays.
func sentByBot(m *models.Message) bool {
	return m.From != nil && m.From.IsBot && m.SenderChat == nil
}

// repliesToBot reports a reply to a message the bot itself sent. Replies to the
// staff's own messages are their own talk and stay unanswered.
func repliesToBot(b *bot.Bot, m *models.Message) bool {
	return m.ReplyToMessage.From != nil && m.ReplyToMessage.From.ID == b.ID()
}

// deliverAnswer sends the user the lead-in and a copy of the staff reply. The
// user's private chat has their user id.
func (d *Desk) deliverAnswer(ctx context.Context, out tg.Sender, tgUser int64, answer *models.Message) error {
	if _, err := out.TrySend(ctx, tgUser, d.texts.Answer); err != nil {
		return err
	}
	_, err := out.TryCopy(ctx, tgUser, answer.Chat.ID, answer.ID)
	return err
}
