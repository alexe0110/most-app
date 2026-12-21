package telegram

import (
	"fmt"
	"html"
	"strings"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/telegram/converter"
	"github.com/alexe0110/most-app/internal/platform/yadisk"
)

// cardText describes one document as HTML (every dynamic part is escaped):
//
//	📄 <b>ВНЖ</b>
//	🗂 Паспорт и ID · PDF · 3 стр. · 194 КБ
//	📅 Сохранён 10.11.2026
//	⏰ Напомню 01.12.2027 в 10:00 (Алматы)
//	☁️ Google Диск · копия в Telegram
//
// chosen is the user's chosen cloud: the one a document not uploaded yet is about.
func cardText(card docsbot.Card) string {
	doc := card.Doc
	b := &strings.Builder{}
	fmt.Fprintf(b, "%s <b>%s</b>\n", typeIcon(doc), html.EscapeString(doc.Title))
	fmt.Fprintf(b, textFactCategory+"\n", html.EscapeString(strings.Join(cardFacts(doc), " · ")))
	fmt.Fprintf(b, textFactSaved+"\n", formatDate(doc.CreatedAt))
	if line := reminderLine(card.Reminder); line != "" {
		b.WriteString(html.EscapeString(line) + "\n")
	}
	if card.Unverified && doc.InDrive() {
		b.WriteString(html.EscapeString(textStorageUnverified))
	} else {
		b.WriteString(html.EscapeString(storageLine(doc, card.Chosen, card.OtherAccount)))
	}
	return b.String()
}

// cardFacts are the details after the category: type, pixel size, pages, file size; unknown ones are left out.
func cardFacts(doc docsbot.Document) []string {
	facts := []string{doc.Category.Label()}
	if t := fileType(doc); t != "" {
		facts = append(facts, t)
	}
	if doc.Width > 0 && doc.Height > 0 {
		facts = append(facts, fmt.Sprintf("%d×%d", doc.Width, doc.Height))
	}
	if doc.PageCount > 0 {
		facts = append(facts, fmt.Sprintf(textFactPages, doc.PageCount))
	}
	if sz := humanSize(doc.FileSize); sz != "" {
		facts = append(facts, sz)
	}
	return facts
}

// storageLine says where the document lives right now (plain text), naming the
// document's cloud (docCloud). A copy in another account (otherAccount) is not
// the bot's to sync: its sync state is not shown, only that it is there.
func storageLine(doc docsbot.Document, chosen docsbot.Provider, otherAccount bool) string {
	cloud := cloudOf(docCloud(doc, chosen))
	switch {
	case doc.BackupStatus == docsbot.BackupPending || doc.BackupStatus == docsbot.BackupUploading:
		return fmt.Sprintf(textStoragePending, cloud.Acc)
	case otherAccount && doc.InDrive() && doc.SyncStatus != docsbot.SyncMissing:
		return fmt.Sprintf(textStorageInOtherAcc, cloud.Title)
	case doc.InDrive() && doc.SyncStatus == docsbot.SyncPending:
		return fmt.Sprintf(textStorageSyncing, cloud.Loc)
	case doc.InDrive() && doc.SyncStatus == docsbot.SyncFailed && doc.SyncReason == docsbot.SyncReasonRevoked:
		return fmt.Sprintf(textStorageSyncRevoked, cloud.Loc)
	case doc.InDrive() && doc.SyncStatus == docsbot.SyncFailed && doc.SyncReason == docsbot.SyncReasonUncertain:
		return fmt.Sprintf(textStorageSyncUncertain, cloud.Loc)
	case doc.InDrive() && doc.SyncStatus == docsbot.SyncFailed && doc.SyncReason == docsbot.SyncReasonManual:
		return textStorageSyncManual
	case doc.InDrive() && doc.SyncStatus == docsbot.SyncFailed:
		return fmt.Sprintf(textStorageSyncFailed, cloud.Loc)
	case doc.InDrive() && doc.SyncStatus == docsbot.SyncMissing:
		return fmt.Sprintf(textStorageMissing, cloud.Loc)
	case doc.InDrive():
		return fmt.Sprintf(textStorageInDrive, cloud.Title)
	case doc.BackupStatus == docsbot.BackupFailed && doc.BackupReason == docsbot.BackupReasonUncertain:
		return textStorageUploadUncertain
	case doc.BackupStatus == docsbot.BackupFailed && doc.BackupReason.Manual():
		if otherAccount {
			return yandexManualCopyText(doc) + " " + textIndependentOtherAccount
		}
		return yandexManualCopyText(doc)
	case doc.BackupStatus == docsbot.BackupFailed:
		return fmt.Sprintf(textStorageFailed, cloud.Acc)
	case doc.BackupStatus == docsbot.BackupTooLarge:
		return fmt.Sprintf(textStorageTooLarge, docsbot.MaxDriveBytes>>20)
	default:
		return textStorageTelegramOnly
	}
}

// mimeTypeLabels names the content types a card shows, by MIME.
var mimeTypeLabels = map[string]string{
	"application/pdf":    "PDF",
	"image/jpeg":         "JPG",
	"image/jpg":          "JPG",
	"image/png":          "PNG",
	"image/webp":         "WEBP",
	"image/heic":         "HEIC",
	"image/heif":         "HEIC",
	"application/msword": "DOC",
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document": "DOCX",
	"application/vnd.ms-excel": "XLS",
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":         "XLSX",
	"application/vnd.ms-powerpoint":                                             "PPT",
	"application/vnd.openxmlformats-officedocument.presentationml.presentation": "PPTX",
	"text/plain":      "TXT",
	"application/zip": "ZIP",
}

// fileType is a short label of the file kind, decided by its MIME type only (a
// title is free text); "" when unknown. A photo has no MIME and reads "Фото".
func fileType(doc docsbot.Document) string {
	mime := strings.ToLower(strings.TrimSpace(strings.SplitN(doc.MIME, ";", 2)[0]))
	if label, ok := mimeTypeLabels[mime]; ok {
		return label
	}
	if doc.Kind == docsbot.KindPhoto {
		return textFactPhoto
	}
	return ""
}

// humanSize formats a byte count in KB or MB; "" when the size is unknown.
func humanSize(n int64) string {
	if n <= 0 {
		return ""
	}
	if kb := (n + 1023) / 1024; kb < 1024 {
		return fmt.Sprintf(textSizeKB, kb)
	}
	return strings.ReplaceAll(fmt.Sprintf("%.1f", float64(n)/(1<<20)), ".", ",") + textSizeMBSuffix
}

// cardKeyboard renders a document's actions. The open button appears only once
// the file is backed up (openButton), the folder button only when the category
// folder exists and the chosen cloud can be linked to by id (cloudLinks).
// yandexFolder is the app folder on Yandex Disk, "" when Yandex is off.
func cardKeyboard(card docsbot.Card, orig, yandexFolder string) *models.InlineKeyboardMarkup {
	return cardKeyboardWith(card, orig, "", yandexFolder)
}

// openButton is the top-row link to a backed-up document's file, or, on Yandex
// Disk, to the folder that holds it. It is decided by the document's own cloud,
// not the chosen one: the file stays where it was uploaded.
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
	text, u := btnCardOpen, fileURL(doc.BackupProvider, doc.RemoteID)
	if doc.BackupProvider == docsbot.ProviderYandex {
		text, u = btnCardOpenFolder, yandexFolderURL(yandexFolder, doc.RemoteID)
		if u == "" && doc.SyncReason == docsbot.SyncReasonManual {
			u = yandexURL(yandexFolder)
		}
	}
	if u == "" {
		return models.InlineKeyboardButton{}, false
	}
	return models.InlineKeyboardButton{Text: text, URL: u}, true
}

// revoked reports a failed sync caused by revoked storage access: retrying cannot
// help until the user reconnects.
func revoked(doc docsbot.Document) bool {
	return doc.InDrive() && doc.SyncStatus == docsbot.SyncFailed && doc.SyncReason == docsbot.SyncReasonRevoked
}

// cardKeyboardWith is cardKeyboard with the consent link of the chosen cloud,
// which replaces "Повторить" on a card whose sync failed because access was
// revoked; without a link such a card has no retry button.
func cardKeyboardWith(card docsbot.Card, orig, reconnectURL, yandexFolder string) *models.InlineKeyboardMarkup {
	doc := card.Doc
	// At most two buttons per row, short labels: more are cut off on narrow screens.
	top := []models.InlineKeyboardButton{{Text: btnCardSend, CallbackData: docCB(actSend, doc.ID)}}
	if btn, ok := openButton(doc, yandexFolder); ok {
		top = append(top, btn)
	}
	rows := [][]models.InlineKeyboardButton{top}
	// Another account's copy is left as it is: no retry or reconnect for it.
	if doc.InDrive() && !card.OtherAccount && !card.Unverified {
		switch doc.SyncStatus {
		case docsbot.SyncFailed:
			switch {
			case doc.SyncReason == docsbot.SyncReasonManual || doc.SyncReason == docsbot.SyncReasonUncertain:
			case !revoked(doc):
				rows = append(rows, []models.InlineKeyboardButton{{Text: btnRetryBackup, CallbackData: docCB(actRetrySync, doc.ID)}})
			case reconnectURL != "":
				rows = append(rows, []models.InlineKeyboardButton{{Text: btnReconnect, URL: reconnectURL}})
			}
		case docsbot.SyncMissing:
			rows = append(rows, []models.InlineKeyboardButton{{Text: btnReupload, CallbackData: docCB(actRetry, doc.ID)}})
		}
	}
	if url := folderURL(card.Chosen, card.CategoryFolderID); url != "" {
		rows = append(rows, []models.InlineKeyboardButton{{Text: fmt.Sprintf(btnOpenFolder, cloudOf(card.Chosen).Loc), URL: url}})
	}
	changeCat := btnChangeCat
	if doc.Category == docsbot.CatInbox {
		changeCat = btnSortInbox
	}
	rows = append(rows, []models.InlineKeyboardButton{
		{Text: btnRename, CallbackData: docCB(actRename, doc.ID)},
		{Text: changeCat, CallbackData: docCB(actChangeCat, doc.ID)},
	}, []models.InlineKeyboardButton{reminderButton(card)})
	var last []models.InlineKeyboardButton
	if converter.Convertible(doc) {
		last = append(last, convertRow(doc.ID, btnConvertCard)...)
	}
	last = append(last, models.InlineKeyboardButton{Text: btnDelete, CallbackData: docCB(actDeleteAsk, doc.ID)})
	rows = append(rows, last)
	if back := backFromOrig(orig); back != "" {
		rows = append(rows, []models.InlineKeyboardButton{{Text: btnBack, CallbackData: back}})
	}
	return &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func formatDate(t time.Time) string {
	return t.Format("02.01.2006")
}
