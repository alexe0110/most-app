package telegram

import (
	"fmt"

	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// renderMore is the «Ещё» screen of a card (HTML).
func renderMore(card docsbot.Card) (string, *models.InlineKeyboardMarkup) {
	doc := card.Doc
	reminder := models.InlineKeyboardButton{Text: btnReminderAdd, CallbackData: docCB(actReminder, doc.ID)}
	if card.Reminder != nil {
		reminder.Text = btnReminderEdit
	}
	actions := []models.InlineKeyboardButton{
		{Text: btnRename, CallbackData: docCB(actRename, doc.ID)},
		{Text: btnChangeCat, CallbackData: docCB(actChangeCat, doc.ID)},
		reminder,
	}
	if _, _, ok := copyFile(doc); ok {
		actions = append(actions, models.InlineKeyboardButton{Text: btnCopy, CallbackData: docCB(actCopy, doc.ID)})
	}
	rows := append(pairRows(actions),
		[]models.InlineKeyboardButton{{Text: btnDelete, CallbackData: docCB(actDeleteAsk, doc.ID)}},
		[]models.InlineKeyboardButton{{Text: btnToCard, CallbackData: docCB(actCardBack, doc.ID)}})
	return cardHead(doc) + "\n" + fmt.Sprintf(textFactSaved, formatDate(doc.CreatedAt)), &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}
