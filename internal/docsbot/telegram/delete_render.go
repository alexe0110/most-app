package telegram

import (
	"fmt"
	"html"

	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/emoji"
)

// cloudState is the user's connected cloud ("" for none); known is false when it
// could not be read.
type cloudState struct {
	active docsbot.Provider
	known  bool
}

// renderDeleteConfirm is the question before a document is deleted (HTML): what
// goes and what becomes of the cloud file. A copy on Yandex Disk stays, so its
// folder is one press away while the bot still knows it.
func renderDeleteConfirm(card docsbot.Card, cloud cloudState, yandexFolder string) (string, *models.InlineKeyboardMarkup) {
	doc := card.Doc
	text := emoji.Trash.Tag() + " " + fmt.Sprintf(textDeleteConfirm, html.EscapeString(doc.Title)) + "\n\n" + textDeleteCatalog
	if card.Reminder != nil && card.Reminder.Ahead {
		text += " " + textDeleteReminder
	}
	rows := [][]models.InlineKeyboardButton{{
		{Text: btnDeleteYes, CallbackData: docCB(actDeleteYes, doc.ID), Style: styleDanger},
		{Text: btnCancel, CallbackData: docCB(actDeleteNo, doc.ID)},
	}}
	if open, ok := openButton(doc, yandexFolder); ok && docCloud(doc, card.Chosen) == docsbot.ProviderYandex {
		rows = append(rows, []models.InlineKeyboardButton{open})
	}
	return text + "\n" + deleteConsequence(card, cloud), &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

// deleteConsequence (HTML) says what deleting the document does to its cloud
// file. The cases follow what the deletion itself decides on
// (docsbot.Syncs.DeleteDocument), in the same order.
func deleteConsequence(card docsbot.Card, state cloudState) string {
	doc, cloud := card.Doc, cloudOf(docCloud(card.Doc, card.Chosen))
	kept := doc.InDrive() && doc.SyncStatus != docsbot.SyncMissing
	switch {
	case outcomeUnknown(doc):
		if doc.BackupReason == docsbot.BackupReasonUncertain {
			// The row does not name the cloud, and the user may have chosen another since.
			cloud = cloudOf(doc.BackupProvider)
		}
		text := fmt.Sprintf(textDeleteUnknown, cloud.Loc)
		if folder, name, ok := copyFile(doc); ok {
			text += "\n" + fmt.Sprintf(textYandexFile, html.EscapeString(name), html.EscapeString(folder))
		}
		return text
	case doc.BackupReason == docsbot.BackupReasonIndependent, kept && doc.BackupProvider == docsbot.ProviderYandex:
		return fmt.Sprintf(textDeleteUnchanged, cloud.Loc)
	case !kept:
		return textDeleteTelegram
	case card.OtherAccount:
		return fmt.Sprintf(textDeleteOtherAccount, cloud.Loc)
	case !state.known:
		return fmt.Sprintf(textDeleteUnchecked, cloud.Dat)
	case state.active != doc.BackupProvider:
		return fmt.Sprintf(textDeleteNotConnected, cloud.Loc)
	case card.Unverified:
		return fmt.Sprintf(textDeleteTrashUnverified, cloud.Gen)
	}
	return fmt.Sprintf(textDeleteTrash, cloud.Gen)
}

// outcomeUnknown reports a write to the cloud whose result is not recorded: the
// file may be there or not, whatever the document says.
func outcomeUnknown(doc docsbot.Document) bool {
	return doc.BackupStatus == docsbot.BackupUploading ||
		doc.BackupReason == docsbot.BackupReasonUncertain || doc.BackupReason == docsbot.BackupReasonManual ||
		doc.SyncReason == docsbot.SyncReasonInFlight || doc.SyncReason == docsbot.SyncReasonUncertain
}
