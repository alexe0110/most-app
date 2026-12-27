package telegram

import (
	"fmt"
	"strconv"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/emoji"
)

// expiryQuote (HTML) is a document's expiry, in force or over, with the reminder
// still to come. A closed reminder is left out: the bot does not know whether
// the user got it.
func expiryQuote(r docsbot.Reminder) string {
	until := textExpiryUntil
	if r.Expired {
		until = textExpiryOver
	}
	text := fmt.Sprintf("%s <b>%s</b>", emoji.Cal.Tag(), fmt.Sprintf(until, formatDay(r.ExpiresOn)))
	if r.Ahead {
		at := r.RemindAt
		text += "\n" + emoji.Bell.Tag() + " " + fmt.Sprintf(textFactReminder, formatDay(docsbot.DateOf(at)), formatClock(at), zoneShort(at))
	}
	return "<blockquote>" + text + "</blockquote>"
}

// renderReminder is the screen of a document's reminder (HTML): the expiry,
// when the reminder fires or that its time has passed, and what can be changed.
func renderReminder(card docsbot.Card) (string, *models.InlineKeyboardMarkup) {
	r, id := card.Reminder, card.Doc.ID
	text := cardTitle(card.Doc) + "\n\n" + expiryQuote(*r)
	if !r.Ahead {
		text += "\n\n" + textReminderDone
	}
	return text, &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{
		{{Text: btnReminderDate, CallbackData: docCB(actReminderDate, id)}},
		{{Text: btnReminderLeads, CallbackData: docCB(actReminderLeads, id, dateArg(r.ExpiresOn))}},
		{{Text: btnReminderDelete, CallbackData: docCB(actReminderDelete, id)}},
		{{Text: btnToCard, CallbackData: docCB(actCardBack, id)}},
	}}
}

// renderLeads asks when to remind of the expiry date (HTML): one button
// per lead still open, with the day it fires on, and «Отмена» back to the card.
// opts is not empty.
func renderLeads(id docsbot.DocumentID, date docsbot.Date, opts []docsbot.ReminderOption) (string, *models.InlineKeyboardMarkup) {
	at := opts[0].At
	text := emoji.Bell.Tag() + " " + fmt.Sprintf(textReminderLeads, formatDay(date), formatClock(at), zoneShort(at))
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

// upcomingRunes is the longest button of the upcoming expiries, its date
// included: a phone cuts the end of a longer one, and with it the number that
// tells equal rows apart.
const upcomingRunes = 35

// renderUpcoming lists the upcoming expiries (HTML), soonest first, a
// card-opening button per document, and the way back to the catalog.
func renderUpcoming(list []docsbot.UpcomingReminder) (string, *models.InlineKeyboardMarkup) {
	text := textUpcomingTitle
	if len(list) == 0 {
		text = textUpcomingEmpty
	}
	upcoming := make([]listRow, len(list))
	for i, r := range list {
		upcoming[i] = listRow{lead: formatDay(r.ExpiresOn) + " · ", title: r.Title}
	}
	rows := make([][]models.InlineKeyboardButton, 0, len(list)+1)
	for i, label := range listLabels(upcoming, upcomingRunes) {
		rows = append(rows, []models.InlineKeyboardButton{{Text: label, CallbackData: docCB(actOpenCard, list[i].DocID, "u")}})
	}
	return emoji.Cal.Tag() + " " + text, &models.InlineKeyboardMarkup{InlineKeyboard: append(rows, toCatalogRow())}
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

// zoneShort names the zone of t: its city, or its UTC offset for
// a zone without a name here.
func zoneShort(t time.Time) string {
	if city := zoneCity(t.Location()); city != "" {
		return city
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
