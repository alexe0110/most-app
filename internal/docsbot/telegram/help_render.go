package telegram

import (
	"fmt"
	"strings"

	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/emoji"
	"github.com/alexe0110/most-app/internal/platform/fileop"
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
	return fmt.Sprintf(textStart, emoji.Folder.Tag(), emoji.Clip.Tag()), &models.InlineKeyboardMarkup{
		InlineKeyboard: [][]models.InlineKeyboardButton{{{Text: btnHowItWorks, CallbackData: docCB(actHelp, "")}}},
	}
}

// renderHelp is the help (HTML) with a button per topic. Sending to other chats
// needs the bot's name, so without one there is no such topic.
func renderHelp(info screenInfo) (string, *models.InlineKeyboardMarkup) {
	text := fmt.Sprintf(textHelp, emoji.Help.Tag(), emoji.Search.Tag(), emoji.Inbox.Tag())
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
	text := fmt.Sprintf(textHelpExpiry, emoji.Cal.Tag(), formatDay(date), listOr(leads), emoji.Bell.Tag(), formatClock(at), zoneShort(at))
	return text, topicKeyboard(emoji.Folder.On(models.InlineKeyboardButton{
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
	return fmt.Sprintf(textHelpCloud, emoji.Cloud.Tag(), listOr(clouds), docsbot.MaxDriveBytes>>20), topicKeyboard(settingsButton(btnCloud, settingsCloud))
}

// renderHelpPDF explains the PDF of an album; tools: Most Tools can be offered for
// the rest.
func renderHelpPDF(tools bool) (string, *models.InlineKeyboardMarkup) {
	text := fmt.Sprintf(textHelpPDF, emoji.File.Tag(), fileop.MaxPhotos, fileop.MaxPhotosBytes>>20) + "\n\n"
	if tools {
		return text + textHelpPDFTools, topicKeyboard(toolsButton())
	}
	return text + textHelpPDFOnly, topicKeyboard()
}

func renderHelpChats(info screenInfo) (string, *models.InlineKeyboardMarkup) {
	return fmt.Sprintf(textHelpChats, emoji.Send.Tag()) + "\n\n" + inlineHow(info), topicKeyboard(settingsButton(btnInline, settingsInline))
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
