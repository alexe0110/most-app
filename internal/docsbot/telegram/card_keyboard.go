package telegram

import (
	"fmt"

	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/emoji"
	"github.com/alexe0110/most-app/internal/platform/yadisk"
)

// stylePrimary marks the main action of a screen, styleDanger the press that
// deletes something for good.
const (
	stylePrimary = "primary"
	styleDanger  = "danger"
)

// cardView is a card with what its keyboard needs besides the document.
type cardView struct {
	card docsbot.Card
	// orig is where the card was opened from, see originKey.
	orig string
	// status is the live upload status the card is drawn on, "" for any other
	// card: there a failed upload is repeated through its status message, and
	// another card becomes the status of the upload it repeats.
	status docsbot.StatusMessageID
	// reconnectURL is the consent link that gives back the lost access to the
	// copy, for a card that canReconnect; "" leaves the button out.
	reconnectURL string
	// yandexFolder is the app folder on Yandex Disk, "" when Yandex is off.
	yandexFolder string
}

// keyboard has the one thing a card is for, sending the file, on top; then what
// the document needs right now, the way to its copy and the rest behind «Ещё».
func (v cardView) keyboard() *models.InlineKeyboardMarkup {
	doc := v.card.Doc
	rows := [][]models.InlineKeyboardButton{{
		emoji.Send.On(models.InlineKeyboardButton{Text: btnCardSend, CallbackData: docCB(actSend, doc.ID), Style: stylePrimary}),
	}}
	if btn, ok := v.fixButton(); ok {
		rows = append(rows, []models.InlineKeyboardButton{btn})
	}
	if btn, ok := findCopyButton(v.card); ok {
		rows = append(rows, []models.InlineKeyboardButton{btn})
	}
	if doc.Category == docsbot.CatInbox {
		rows = append(rows, []models.InlineKeyboardButton{{Text: btnPickCategory, CallbackData: docCB(actChangeCat, doc.ID)}})
	}
	more := models.InlineKeyboardButton{Text: btnCardMore, CallbackData: docCB(actMore, doc.ID)}
	if open, ok := openButton(doc, v.yandexFolder); ok {
		rows = append(rows, []models.InlineKeyboardButton{open, more})
	} else {
		rows = append(rows, []models.InlineKeyboardButton{more})
	}
	if folder, ok := folderButton(v.card.Chosen, v.card.CategoryFolderID); ok {
		rows = append(rows, []models.InlineKeyboardButton{folder})
	}
	if back := backFromOrig(v.orig); back != "" {
		rows = append(rows, []models.InlineKeyboardButton{{Text: btnToList, CallbackData: back}})
	}
	return &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

// fixButton is the one action that can mend the document's cloud copy, false
// when there is nothing to mend or the bot cannot: an outcome that is not known
// must not be repeated blindly, a copy in another account, or in one that is not
// known, is left as it is, a lost one goes back only to its own cloud, and
// nothing is uploaded without a working connection.
func (v cardView) fixButton() (models.InlineKeyboardButton, bool) {
	doc := v.card.Doc
	switch {
	case doc.BackupStatus == docsbot.BackupFailed:
		btn := models.InlineKeyboardButton{Text: btnRetryUpload, CallbackData: docCB(actRetry, doc.ID)}
		if v.status != "" {
			btn.CallbackData = docCB(actRetryBatch, "", string(v.status))
		}
		return btn, doc.UploadRetryable() && v.card.CanUpload
	case !doc.InDrive() || v.card.OtherAccount || v.card.Unverified:
		return models.InlineKeyboardButton{}, false
	case doc.SyncStatus == docsbot.SyncMissing:
		return models.InlineKeyboardButton{Text: btnReupload, CallbackData: docCB(actRetry, doc.ID)}, v.card.CanUpload && !copyElsewhere(v.card)
	case revoked(doc):
		return models.InlineKeyboardButton{Text: btnReconnect, URL: v.reconnectURL}, v.reconnectURL != "" && v.canReconnect()
	}
	btn := models.InlineKeyboardButton{Text: btnRetrySync, CallbackData: docCB(actRetrySync, doc.ID)}
	return btn, doc.SyncStatus == docsbot.SyncFailed &&
		doc.SyncReason != docsbot.SyncReasonManual && doc.SyncReason != docsbot.SyncReasonUncertain
}

// copyElsewhere reports a copy in another cloud than the chosen one.
func copyElsewhere(card docsbot.Card) bool {
	return card.Doc.InDrive() && card.Chosen != "" && card.Doc.BackupProvider != card.Chosen
}

// canReconnect reports that access to the copy was lost and the reconnect consent
// gives it back. That consent opens the chosen cloud, Google Drive when there is
// none or Yandex is off, and the copy may be in the other one.
func (v cardView) canReconnect() bool {
	consent := docsbot.ProviderGoogle
	if v.card.Chosen == docsbot.ProviderYandex && v.yandexFolder != "" {
		consent = docsbot.ProviderYandex
	}
	return revoked(v.card.Doc) && !v.card.OtherAccount && !v.card.Unverified && v.card.Doc.BackupProvider == consent
}

// revoked reports a failed sync caused by revoked storage access: retrying cannot
// help until the user reconnects.
func revoked(doc docsbot.Document) bool {
	return doc.InDrive() && doc.SyncStatus == docsbot.SyncFailed && doc.SyncReason == docsbot.SyncReasonRevoked
}

// folderButton is the link to a category's folder id in the cloud p; false when
// the folder is not known or the bot cannot link to it (cloudLinks).
func folderButton(p docsbot.Provider, id string) (models.InlineKeyboardButton, bool) {
	url := folderURL(p, id)
	return emoji.Folder.On(models.InlineKeyboardButton{Text: fmt.Sprintf(btnOpenFolder, cloudOf(p).Loc), URL: url}), url != ""
}

// openButton is the link to a backed-up document's file or, on Yandex Disk, to
// the folder that holds it; false when there is no link to give (cloudLinks). It
// is decided by the document's own cloud, not the chosen one: the file stays
// where it was uploaded.
func openButton(doc docsbot.Document, yandexFolder string) (models.InlineKeyboardButton, bool) {
	if doc.BackupStatus == docsbot.BackupFailed && (doc.BackupReason == docsbot.BackupReasonManual || doc.BackupReason == docsbot.BackupReasonIndependent) {
		url := yandexURL(yandexFolder)
		if doc.RemoteID != "" {
			url = yandexFolderURL(yandexFolder, doc.RemoteID)
		} else if doc.BackupReason == docsbot.BackupReasonIndependent {
			url = yandexURL(yandexFolder, yadisk.CopiesFolder)
		}
		return models.InlineKeyboardButton{Text: btnCardOpenFolder, URL: url}, url != ""
	}
	if !doc.InDrive() || doc.SyncStatus == docsbot.SyncMissing {
		return models.InlineKeyboardButton{}, false
	}
	text, u := cloudOf(doc.BackupProvider).Title, fileURL(doc.BackupProvider, doc.RemoteID)
	if doc.BackupProvider == docsbot.ProviderYandex {
		text, u = btnCardOpenFolder, yandexFolderURL(yandexFolder, doc.RemoteID)
		if u == "" && doc.SyncReason == docsbot.SyncReasonManual {
			u = yandexURL(yandexFolder)
		}
	}
	return models.InlineKeyboardButton{Text: text, URL: u}, u != ""
}
