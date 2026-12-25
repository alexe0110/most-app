package telegram

import (
	"fmt"
	"html"
	"strconv"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// reminderLine is the card's line about the document's reminder (plain text),
// "" without one.
func reminderLine(r *docsbot.Reminder) string {
	switch {
	case r == nil:
		return ""
	case r.SentAt.IsZero():
		return fmt.Sprintf(textFactReminder, formatDay(docsbot.DateOf(r.RemindAt)), formatClock(r.RemindAt), zoneShort(r.RemindAt))
	default:
		return fmt.Sprintf(textFactExpiry, formatDay(r.ExpiresOn))
	}
}

// reminderButton is the card's «⏰» button: «⏰ Срок» without a reminder, the
// expiry date with one. Either opens actReminder, which decides on the stored
// state, so a card drawn without the reminder still leads to the right screen.
func reminderButton(card docsbot.Card) models.InlineKeyboardButton {
	text := btnReminderAdd
	if card.Reminder != nil {
		text = btnReminderUntil + formatDay(card.Reminder.ExpiresOn)
	}
	return models.InlineKeyboardButton{Text: text, CallbackData: docCB(actReminder, card.Doc.ID)}
}

// renderReminder is the screen of a document's reminder (HTML): the
// expiry, when the reminder fires or that it is closed, and what can be changed.
func renderReminder(card docsbot.Card) (string, *models.InlineKeyboardMarkup) {
	r, id := card.Reminder, card.Doc.ID
	text := fmt.Sprintf(textReminderScreen, html.EscapeString(card.Doc.Title), formatDay(r.ExpiresOn)) + "\n"
	if r.SentAt.IsZero() {
		text += fmt.Sprintf(textReminderNext, formatDay(docsbot.DateOf(r.RemindAt)), formatClock(r.RemindAt), zoneShort(r.RemindAt))
	} else {
		text += textReminderDone
	}
	return text, &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{
		{{Text: btnReminderDate, CallbackData: docCB(actReminderDate, id)}},
		{{Text: btnReminderLeads, CallbackData: docCB(actReminderLeads, id, dateArg(r.ExpiresOn))}},
		{{Text: btnReminderDelete, CallbackData: docCB(actReminderDelete, id)}},
		{{Text: btnBack, CallbackData: docCB(actCardBack, id)}},
	}}
}

// renderLeads asks when to remind of the expiry date (HTML): one button
// per lead still open, with the day it fires on, and «Отмена» back to the card.
// opts is not empty.
func renderLeads(id docsbot.DocumentID, date docsbot.Date, opts []docsbot.ReminderOption) (string, *models.InlineKeyboardMarkup) {
	at := opts[0].At
	text := fmt.Sprintf(textReminderLeads, formatDay(date), formatClock(at), zoneLong(at))
	rows := make([][]models.InlineKeyboardButton, 0, len(opts)+1)
	for _, o := range opts {
		rows = append(rows, []models.InlineKeyboardButton{{
			Text:         leadLabel(o.LeadDays) + " · " + formatDay(docsbot.DateOf(o.At)),
			CallbackData: docCB(actReminderSet, id, dateArg(date), strconv.Itoa(o.LeadDays)),
		}})
	}
	rows = append(rows, []models.InlineKeyboardButton{{Text: btnCancel, CallbackData: docCB(actCardBack, id)}})
	return text, &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

// leadLabel names a lead: «За 7 дней», or «В день срока» for 0.
func leadLabel(days int) string {
	if days == 0 {
		return textReminderLeadOnDay
	}
	return fmt.Sprintf(textReminderLeadBefore, days, plural(days, pluralDayOne, pluralDayFew, pluralDayMany))
}

// renderUpcoming lists the upcoming expiries, soonest first, a card-opening
// button per document, and the way back to the catalog.
func renderUpcoming(list []docsbot.UpcomingReminder) (string, *models.InlineKeyboardMarkup) {
	text := textUpcomingTitle
	if len(list) == 0 {
		text = textUpcomingEmpty
	}
	rows := make([][]models.InlineKeyboardButton, 0, len(list)+1)
	for _, r := range list {
		rows = append(rows, []models.InlineKeyboardButton{{
			Text:         formatDay(r.ExpiresOn) + " · " + truncateMiddle(r.Title, listTitleRunes),
			CallbackData: docCB(actOpenCard, r.DocID, "u"),
		}})
	}
	rows = append(rows, []models.InlineKeyboardButton{{Text: btnBackToCats, CallbackData: docCB(actListBack, "")}})
	return text, &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

// reminderDueKeyboard is the reminder's button: it opens the document's card,
// with no way back, as the message came from nowhere.
func reminderDueKeyboard(id docsbot.DocumentID) *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{{
		{Text: btnReminderOpenDoc, CallbackData: docCB(actOpenCard, id)},
	}}}
}

// formatDay writes a calendar date as dd.mm.yyyy.
func formatDay(d docsbot.Date) string {
	return fmt.Sprintf("%02d.%02d.%04d", d.Day, int(d.Month), d.Year)
}

// formatClock writes the time of day of t, in t's zone, as hh:mm.
func formatClock(t time.Time) string { return t.Format("15:04") }

// zoneShort names the zone of t for the card: its city, or its UTC offset for
// a zone without a name here.
func zoneShort(t time.Time) string {
	if city := zoneCity(t.Location()); city != "" {
		return city
	}
	return utcOffset(t)
}

// zoneLong is zoneShort with the offset: «Алматы (UTC+5)».
func zoneLong(t time.Time) string {
	if city := zoneCity(t.Location()); city != "" {
		return city + " (" + utcOffset(t) + ")"
	}
	return utcOffset(t)
}

// zoneCity is the city a zone is shown by, "" for a zone without one.
func zoneCity(loc *time.Location) string {
	if loc.String() == "Asia/Almaty" {
		return textZoneAlmaty
	}
	return ""
}

// utcOffset is t's offset from UTC: «UTC+5», «UTC-3:30», «UTC+0».
func utcOffset(t time.Time) string {
	_, off := t.Zone()
	sign := "+"
	if off < 0 {
		sign, off = "-", -off
	}
	if m := off % 3600 / 60; m != 0 {
		return fmt.Sprintf("UTC%s%d:%02d", sign, off/3600, m)
	}
	return fmt.Sprintf("UTC%s%d", sign, off/3600)
}
