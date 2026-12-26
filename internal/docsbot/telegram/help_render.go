package telegram

import (
	"fmt"
	"strings"

	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// Topics of the help, the argument of actHelp.
const (
	helpExpiry = "exp"
	helpCloud  = "cloud"
	helpPDF    = "pdf"
	helpChats  = "chats"
)

// renderStart greets a user without documents (HTML).
func renderStart() (string, *models.InlineKeyboardMarkup) {
	return fmt.Sprintf(textStart, iconFolder.tag(), iconClip.tag()), &models.InlineKeyboardMarkup{
		InlineKeyboard: [][]models.InlineKeyboardButton{{{Text: btnHowItWorks, CallbackData: docCB(actHelp, "")}}},
	}
}

// renderHelp is the help (HTML) with a button per topic. Sending to other chats
// needs the bot's name, so without one there is no such topic.
func renderHelp(info screenInfo) (string, *models.InlineKeyboardMarkup) {
	text := fmt.Sprintf(textHelp, iconHelp.tag(), iconSearch.tag(), iconInbox.tag())
	if link := privacyLink(info); link != "" {
		text += "\n\n" + link
	}
	files := []models.InlineKeyboardButton{topicButton(btnHelpPDF, helpPDF)}
	if info.botUsername != "" {
		files = append(files, topicButton(btnHelpChats, helpChats))
	}
	return text, &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{
		{topicButton(btnHelpExpiry, helpExpiry), topicButton(btnHelpCloud, helpCloud)},
		files,
		{feedbackButton(fbHelp)},
	}}
}

func topicButton(label, topic string) models.InlineKeyboardButton {
	return models.InlineKeyboardButton{Text: label, CallbackData: docCB(actHelp, "", topic)}
}

// renderHelpExpiry explains expiries and reminders: date shows the format, opts
// are what the bot offers for it, not empty.
func renderHelpExpiry(date docsbot.Date, opts []docsbot.ReminderOption) (string, *models.InlineKeyboardMarkup) {
	leads := make([]string, len(opts))
	for i, o := range opts {
		leads[i] = helpLead(o.LeadDays)
	}
	at := opts[0].At
	text := fmt.Sprintf(textHelpExpiry, iconCal.tag(), formatDay(date), listOr(leads), iconBell.tag(), formatClock(at), zoneShort(at))
	return text, topicKeyboard(iconFolder.on(models.InlineKeyboardButton{
		Text: btnMyDocs, CallbackData: docCB(actListBack, ""), Style: stylePrimary,
	}))
}

// helpLead names a lead in a sentence: «за 30 дней», «за неделю», «в день срока».
func helpLead(days int) string {
	switch days {
	case 0:
		return textHelpLeadOnDay
	case 1:
		return textHelpLeadDay
	case 7:
		return textHelpLeadWeek
	}
	return fmt.Sprintf(textHelpLeadDays, days, plural(days, pluralDayOne, pluralDayFew, pluralDayMany))
}

func renderHelpCloud(info screenInfo) (string, *models.InlineKeyboardMarkup) {
	clouds := make([]string, len(info.clouds))
	for i, p := range info.clouds {
		clouds[i] = cloudOf(p).Nom
	}
	return fmt.Sprintf(textHelpCloud, iconCloud.tag(), listOr(clouds), docsbot.MaxDriveBytes>>20), topicKeyboard(settingsButton(btnCloud, settingsCloud))
}

// renderHelpPDF explains the work with PDFs; tools is the offer of Most Tools, if any.
func renderHelpPDF(tools ...models.InlineKeyboardButton) (string, *models.InlineKeyboardMarkup) {
	return fmt.Sprintf(textHelpPDF, iconFile.tag()), topicKeyboard(tools...)
}

func renderHelpChats(info screenInfo) (string, *models.InlineKeyboardMarkup) {
	return fmt.Sprintf(textHelpChats, iconSend.tag()) + "\n\n" + inlineHow(info), topicKeyboard(settingsButton(btnInline, settingsInline))
}

// topicKeyboard is the action of a topic, if it has one, and the way back.
func topicKeyboard(action ...models.InlineKeyboardButton) *models.InlineKeyboardMarkup {
	var rows [][]models.InlineKeyboardButton
	for _, btn := range action {
		rows = append(rows, []models.InlineKeyboardButton{btn})
	}
	return &models.InlineKeyboardMarkup{InlineKeyboard: append(rows, []models.InlineKeyboardButton{
		{Text: btnToHelp, CallbackData: docCB(actHelp, "")},
	})}
}

// listOr writes the items as «a, b или c».
func listOr(items []string) string {
	last := len(items) - 1
	if last < 1 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:last], ", ") + textListOr + items[last]
}
