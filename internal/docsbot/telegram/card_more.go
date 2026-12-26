package telegram

import (
	"fmt"

	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/telegram/converter"
)

// renderMore is the «Ещё» screen of a card (HTML).
func renderMore(card docsbot.Card) (string, *models.InlineKeyboardMarkup) {
	doc := card.Doc
	rows := [][]models.InlineKeyboardButton{{
		{Text: btnRename, CallbackData: docCB(actRename, doc.ID)},
		{Text: btnChangeCat, CallbackData: docCB(actChangeCat, doc.ID)},
	}}
	var row []models.InlineKeyboardButton
	if card.Reminder == nil {
		row = append(row, models.InlineKeyboardButton{Text: btnReminderAdd, CallbackData: docCB(actReminder, doc.ID)})
	} else { // the longer label takes a row of its own
		rows = append(rows, []models.InlineKeyboardButton{{Text: btnReminderEdit, CallbackData: docCB(actReminder, doc.ID)}})
	}
	if converter.Convertible(doc) {
		row = append(row, convertRow(doc.ID, btnConvertCard)...)
	}
	if len(row) > 0 {
		rows = append(rows, row)
	}
	if _, _, ok := copyFile(doc); ok {
		rows = append(rows, []models.InlineKeyboardButton{{Text: btnCopy, CallbackData: docCB(actCopy, doc.ID)}})
	}
	rows = append(rows,
		[]models.InlineKeyboardButton{{Text: btnDelete, CallbackData: docCB(actDeleteAsk, doc.ID)}},
		[]models.InlineKeyboardButton{{Text: btnToCard, CallbackData: docCB(actCardBack, doc.ID)}})
	return cardHead(doc) + "\n" + fmt.Sprintf(textFactSaved, formatDate(doc.CreatedAt)), &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}
