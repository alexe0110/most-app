package telegram

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// onReminder opens the card's expiry: the reminder screen when the document
// has a reminder, otherwise the prompt for the date.
func (d *docs) onReminder(ctx context.Context, b *bot.Bot, p press) {
	if p.data.docID == "" || !p.hasMsg {
		return
	}
	card, ok := d.loadCard(ctx, b, p, p.data.docID)
	if !ok {
		return
	}
	if card.Reminder == nil {
		d.askExpiry(ctx, b, p.tgUser, expiryEntry(p), textExpiryPrompt)
		return
	}
	text, kb := renderReminder(card)
	d.out(b).Edit(ctx, p.chatID, p.msgID, text, tg.WithKeyboard(kb))
}

// onReminderDate asks for a new expiry date.
func (d *docs) onReminderDate(ctx context.Context, b *bot.Bot, p press) {
	if p.data.docID == "" || !p.hasMsg {
		return
	}
	d.askExpiry(ctx, b, p.tgUser, expiryEntry(p), textExpiryPrompt)
}

// onReminderLeads offers the leads for the date in the button.
func (d *docs) onReminderLeads(ctx context.Context, b *bot.Bot, p press) {
	date, ok := p.data.reminderDate()
	if p.data.docID == "" || !p.hasMsg || !ok {
		return
	}
	d.showLeads(ctx, b, p.tgUser, expiryEntry(p), date, "")
}

// onReminderSet saves the chosen lead for the date and shows the card with the
// reminder. A lead whose moment passed since it was offered offers the rest
// again; a date that is no longer ahead asks for another.
func (d *docs) onReminderSet(ctx context.Context, b *bot.Bot, p press) {
	date, okDate := p.data.reminderDate()
	lead, okLead := p.data.reminderLead()
	if p.data.docID == "" || !p.hasMsg || !okDate || !okLead {
		return
	}
	card, err := d.svc.SetReminder(ctx, p.user, p.data.docID, date, lead)
	switch {
	case errors.Is(err, docsbot.ErrNotFound):
		d.gone(ctx, b, p.chatID, p.msgID)
	case errors.Is(err, docsbot.ErrLeadUnavailable):
		d.showLeads(ctx, b, p.tgUser, expiryEntry(p), date, textReminderLeadGone)
	case expiryHint(err) != "":
		d.askExpiry(ctx, b, p.tgUser, expiryEntry(p), expiryHint(err))
	case err != nil:
		d.fail(ctx, b, p.chatID, "set reminder", err)
	default:
		d.log.InfoContext(ctx, "reminder set", "user_id", p.user, "doc_id", p.data.docID, "lead_days", lead)
		d.showCard(ctx, b, p.user, p.chatID, p.msgID, card, d.origin(p.chatID, p.msgID))
	}
}

// onReminderDelete removes the reminder and shows the card without it.
func (d *docs) onReminderDelete(ctx context.Context, b *bot.Bot, p press) {
	if p.data.docID == "" || !p.hasMsg {
		return
	}
	card, err := d.svc.DeleteReminder(ctx, p.user, p.data.docID)
	switch {
	case errors.Is(err, docsbot.ErrNotFound):
		d.gone(ctx, b, p.chatID, p.msgID)
	case err != nil:
		d.fail(ctx, b, p.chatID, "delete reminder", err)
	default:
		d.log.InfoContext(ctx, "reminder deleted", "user_id", p.user, "doc_id", p.data.docID)
		d.showCard(ctx, b, p.user, p.chatID, p.msgID, card, d.origin(p.chatID, p.msgID))
	}
}

// onUpcoming shows the upcoming expiries in place of the catalog.
func (d *docs) onUpcoming(ctx context.Context, b *bot.Bot, p press) {
	if !p.hasMsg {
		return
	}
	list, err := d.svc.UpcomingReminders(ctx, p.user)
	if err != nil {
		d.fail(ctx, b, p.chatID, "upcoming reminders", err)
		return
	}
	text, kb := renderUpcoming(list)
	d.out(b).Edit(ctx, p.chatID, p.msgID, text, tg.WithKeyboard(kb))
}

// applyExpiry takes the typed date: the user's message is removed, as with a
// rename, then the prompt message offers the leads, or tells what was wrong
// and keeps waiting.
func (d *docs) applyExpiry(ctx context.Context, b *bot.Bot, e renameEntry, m *models.Message) {
	// Cosmetic: a failure (too old, no right) is no reason to refuse the date.
	out := d.out(b)
	out.LogFailure(ctx, slog.LevelWarn, "delete user message", out.TryDelete(ctx, m.Chat.ID, m.ID))
	date, err := d.svc.ParseExpiry(m.Text)
	if hint := expiryHint(err); hint != "" {
		d.askExpiry(ctx, b, m.From.ID, e, hint)
		return
	}
	d.showLeads(ctx, b, m.From.ID, e, date, "")
}

// showLeads turns the prompt message into the choice of leads for the date,
// headed by note when it is not empty. A date that is no longer ahead asks
// for another.
func (d *docs) showLeads(ctx context.Context, b *bot.Bot, tgUser int64, e renameEntry, date docsbot.Date, note string) {
	opts, err := d.svc.ReminderOptions(date)
	if hint := expiryHint(err); hint != "" || len(opts) == 0 {
		if hint == "" {
			hint = textExpiryPast
		}
		d.askExpiry(ctx, b, tgUser, e, hint)
		return
	}
	text, kb := renderLeads(e.id, date, opts)
	if note != "" {
		text = note + "\n\n" + text
	}
	d.out(b).Edit(ctx, e.chat, e.msg, text, tg.WithKeyboard(kb))
}

// askExpiry arms the date prompt and shows text in the prompt message, with
// «Отмена» back to the card. Typing the date is the next text message.
func (d *docs) askExpiry(ctx context.Context, b *bot.Bot, tgUser int64, e renameEntry, text string) {
	d.renames.Set(tgUser, e)
	d.out(b).Edit(ctx, e.chat, e.msg, text, tg.WithKeyboard(renameCancelKeyboard(e.id)))
}

// expiryEntry is the date prompt on the pressed message for its document.
func expiryEntry(p press) renameEntry {
	return renameEntry{id: p.data.docID, chat: p.chatID, msg: p.msgID, expiry: true}
}

// expiryHint is what to tell about an unusable expiry date, "" for any other
// error or none.
func expiryHint(err error) string {
	switch {
	case errors.Is(err, docsbot.ErrExpiryFormat):
		return textExpiryFormat
	case errors.Is(err, docsbot.ErrExpiryNoSuchDate):
		return textExpiryNoSuchDate
	case errors.Is(err, docsbot.ErrExpiryPast):
		return textExpiryPast
	case errors.Is(err, docsbot.ErrExpiryTooFar):
		return fmt.Sprintf(textExpiryTooFar, docsbot.MaxExpiryYears)
	}
	return ""
}
