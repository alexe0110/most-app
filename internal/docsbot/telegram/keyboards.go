package telegram

import (
	"fmt"
	"html"
	"strings"
	"unicode/utf8"

	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/telegram/converter"
)

// pairRunes is the longest label of a button that shares its row (docs/texts.md).
const pairRunes = 16

// pairRows lays buttons out in their order, two per row. A label too long to
// share a row takes one to itself, and so does a button left without a pair.
func pairRows(buttons []models.InlineKeyboardButton) [][]models.InlineKeyboardButton {
	var rows [][]models.InlineKeyboardButton
	half := false // the last row has room for one more button
	for _, btn := range buttons {
		fits := utf8.RuneCountInString(btn.Text) <= pairRunes
		if half && fits {
			rows[len(rows)-1] = append(rows[len(rows)-1], btn)
			half = false
			continue
		}
		rows = append(rows, []models.InlineKeyboardButton{btn})
		half = fits
	}
	return rows
}

// pickerText (HTML) asks where to save a new file: what it is, as far as known,
// and the question. It has no category yet, so the icon is that of a file, or of
// a photo sent as one.
func pickerText(doc docsbot.Document) string {
	return pickerHead(doc) + "\n\n" + textChooseCategory
}

// pickerHead (HTML) is what a new file is. The title of an unnamed one comes
// with its category; until then its type stands for it.
func pickerHead(doc docsbot.Document) string {
	ic := iconFile
	if doc.Kind == docsbot.KindPhoto {
		ic = iconPhotos
	}
	title, facts := doc.Title, fileFacts(doc)
	switch t := fileType(doc); {
	case title != "":
	case t != "":
		title, facts = t, facts[1:] // the type is the first fact
	default:
		title = textPickerFile
	}
	head := fmt.Sprintf("%s <b>%s</b>", ic.tag(), html.EscapeString(title))
	if len(facts) > 0 {
		head += "\n" + html.EscapeString(strings.Join(facts, " · "))
	}
	return head
}

// categoryKeyboard offers every regular category, two per row. action is
// actCategory or actCategoryGroup for a new document, which gets «Во входящие»
// as the first row, or actSetCategory when changing one: a card is sorted out
// of «Входящие», not into it.
func categoryKeyboard(action string, id docsbot.DocumentID) *models.InlineKeyboardMarkup {
	var rows [][]models.InlineKeyboardButton
	if action == actCategory || action == actCategoryGroup {
		rows = append(rows, []models.InlineKeyboardButton{
			iconInbox.on(models.InlineKeyboardButton{Text: btnToInbox, CallbackData: docCB(action, id, string(docsbot.CatInbox))}),
		})
	}
	categories := make([]models.InlineKeyboardButton, len(docsbot.AllCategories))
	for i, c := range docsbot.AllCategories {
		categories[i] = models.InlineKeyboardButton{Text: c.Label(), CallbackData: docCB(action, id, string(c))}
	}
	return &models.InlineKeyboardMarkup{InlineKeyboard: append(rows, pairRows(categories)...)}
}

// pickerKeyboard is the category picker of a single new file. A file the
// converter can handle gets an extra last row opening the convert menu, and one
// whose metadata can be shown gets «О файле» in that row (alone, if it can't be
// converted).
func pickerKeyboard(doc docsbot.Document) *models.InlineKeyboardMarkup {
	kb := categoryKeyboard(actCategory, doc.ID)
	var row []models.InlineKeyboardButton
	if converter.Convertible(doc) {
		label := btnConvertPicker
		if converter.IsPDF(doc) {
			label = btnConvertPickerPDF
		}
		row = convertRow(doc.ID, label)
	}
	if converter.Inspectable(doc) {
		row = append(row, converter.InfoButton(doc.ID))
	}
	if len(row) > 0 {
		kb.InlineKeyboard = append(kb.InlineKeyboard, row)
	}
	return kb
}

// albumChoiceKeyboard offers an album as one PDF or saved file by file.
func albumChoiceKeyboard(token string, pickDoc docsbot.DocumentID) *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{
		{{Text: btnAlbumPDF, CallbackData: converter.AlbumCB(token)}},
		{{Text: btnAlbumEach, CallbackData: docCB(actGroupPick, pickDoc)}},
	}}
}

// convertRow is a one-button row opening the convert menu of a document.
func convertRow(id docsbot.DocumentID, label string) []models.InlineKeyboardButton {
	return []models.InlineKeyboardButton{{Text: label, CallbackData: converter.MenuCB(id)}}
}

// renameCancelKeyboard is the single "Отмена" button under the rename prompt.
func renameCancelKeyboard(id docsbot.DocumentID) *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{{
		{Text: btnCancel, CallbackData: docCB(actRenameCancel, id)},
	}}}
}

// connectAskKeyboard has a button per cloud, one per row, that opens the screen
// before its consent page; the consent URL is built only when the user asks for it.
func connectAskKeyboard(clouds []docsbot.Provider) *models.InlineKeyboardMarkup {
	rows := make([][]models.InlineKeyboardButton, 0, len(clouds))
	for _, p := range clouds {
		rows = append(rows, []models.InlineKeyboardButton{{
			Text: fmt.Sprintf(btnConnectCloud, cloudOf(p).Nom), CallbackData: docCB(actConnectAsk, "", string(p)),
		}})
	}
	return &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

// connectIntroKeyboard is the screen before a cloud's consent page: go on or step back.
func connectIntroKeyboard(url string, provider docsbot.Provider, id string) *models.InlineKeyboardMarkup {
	cancel := docCB(actConnectNo, "")
	if id != "" {
		cancel = docCB(actConnectNo, "", string(provider), id)
	}
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{{
		{Text: btnContinue, URL: url},
		{Text: btnCancel, CallbackData: cancel},
	}}}
}

// disconnectButton asks to disconnect the chosen cloud p; the confirmation
// replaces the message it is pressed in.
func disconnectButton(p docsbot.Provider) models.InlineKeyboardButton {
	return models.InlineKeyboardButton{Text: fmt.Sprintf(btnDisconnect, cloudOf(p).Nom), CallbackData: docCB(actDisconnectAsk, "")}
}

// disconnectAskKeyboard is disconnectButton alone, under a refused consent.
func disconnectAskKeyboard(p docsbot.Provider) *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{{disconnectButton(p)}}}
}

// disconnectConfirmKeyboard confirms disconnecting the chosen cloud.
func disconnectConfirmKeyboard() *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{{
		{Text: btnDisconnectYes, CallbackData: docCB(actDisconnect, "")},
		{Text: btnCancel, CallbackData: docCB(actDisconnectNo, "")},
	}}}
}

// categoryPickerKeyboard is the category grid of a card with a way back to the card.
func categoryPickerKeyboard(id docsbot.DocumentID) *models.InlineKeyboardMarkup {
	kb := categoryKeyboard(actSetCategory, id)
	kb.InlineKeyboard = append(kb.InlineKeyboard, []models.InlineKeyboardButton{{Text: btnToCard, CallbackData: docCB(actCardBack, id)}})
	return kb
}

func transferOfferKeyboard() *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{{
		{Text: btnTransferYes, CallbackData: docCB(actTransferYes, "")},
		{Text: btnTransferNo, CallbackData: docCB(actTransferNo, "")},
	}}}
}

func retryKeyboard(id docsbot.DocumentID) *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{{
		{Text: btnRetryUpload, CallbackData: docCB(actRetry, id)},
	}}}
}

// openFileKeyboard opens a backed-up document's file in its cloud; the notice
// above it names the cloud. Nil when the bot cannot link to the file there.
func openFileKeyboard(doc docsbot.Document) *models.InlineKeyboardMarkup {
	url := fileURL(doc.BackupProvider, doc.RemoteID)
	if url == "" {
		return nil
	}
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{{
		{Text: cloudOf(doc.BackupProvider).Title, URL: url},
	}}}
}

func reconnectKeyboard(url string) *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{{
		{Text: btnReconnect, URL: url},
	}}}
}

// deleteDataKeyboard is under the delete-data prompt: get everything back first,
// or cancel.
func deleteDataKeyboard() *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{
		{{Text: btnExportAll, CallbackData: docCB(actExport, "")}},
		{{Text: btnCancel, CallbackData: docCB(actDeleteDataNo, "")}},
	}}
}

// exportMoreKeyboard continues the export from where this page ended.
func exportMoreKeyboard(exp docsbot.Export) *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{{
		{Text: fmt.Sprintf(btnExportMore, exp.NextPage()), CallbackData: exportMoreCB(exp.Next)},
	}}}
}

// inlineToggleRow is the «send from any chat» switch: it shows the current state,
// a tap asks for the opposite one.
func inlineToggleRow(enabled bool) []models.InlineKeyboardButton {
	if enabled {
		return []models.InlineKeyboardButton{{Text: btnInlineOn, CallbackData: docCB(actInline, "", "0")}}
	}
	return []models.InlineKeyboardButton{{Text: btnInlineOff, CallbackData: docCB(actInline, "", "1")}}
}
