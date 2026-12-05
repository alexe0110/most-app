package telegram

import (
	"fmt"
	"html"
	"strings"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/telegram/converter"
)

// cardText describes one document as HTML (every dynamic part is escaped):
//
//	📄 <b>ВНЖ</b>
//	🗂 Паспорт и ID · PDF · 3 стр. · 194 КБ
//	📅 10.11.2026
//	☁️ Google Диск · копия в Telegram
//
// chosen is the user's chosen cloud: the one a document not uploaded yet is about.
func cardText(doc docsbot.Document, chosen docsbot.Provider) string {
	b := &strings.Builder{}
	fmt.Fprintf(b, "%s <b>%s</b>\n", typeIcon(doc), html.EscapeString(doc.Title))
	fmt.Fprintf(b, textFactCategory+"\n", html.EscapeString(strings.Join(cardFacts(doc), " · ")))
	fmt.Fprintf(b, textFactSaved+"\n", formatDate(doc.CreatedAt))
	b.WriteString(html.EscapeString(storageLine(doc, chosen)))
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
// document's cloud (docCloud).
func storageLine(doc docsbot.Document, chosen docsbot.Provider) string {
	cloud := cloudOf(docCloud(doc, chosen))
	switch {
	case doc.BackupStatus == docsbot.BackupPending || doc.BackupStatus == docsbot.BackupUploading:
		return fmt.Sprintf(textStoragePending, cloud.Acc)
	case doc.InDrive() && doc.SyncStatus == docsbot.SyncPending:
		return fmt.Sprintf(textStorageSyncing, cloud.Loc)
	case doc.InDrive() && doc.SyncStatus == docsbot.SyncFailed && doc.SyncReason == docsbot.SyncReasonRevoked:
		return fmt.Sprintf(textStorageSyncRevoked, cloud.Loc)
	case doc.InDrive() && doc.SyncStatus == docsbot.SyncFailed:
		return fmt.Sprintf(textStorageSyncFailed, cloud.Loc)
	case doc.InDrive() && doc.SyncStatus == docsbot.SyncMissing:
		return fmt.Sprintf(textStorageMissing, cloud.Loc)
	case doc.InDrive():
		return fmt.Sprintf(textStorageInDrive, cloud.Nom)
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

// folderURL is the Drive web link to a folder.
func folderURL(id string) string { return "https://drive.google.com/drive/folders/" + id }

// cardKeyboard renders a document's actions. "Открыть" appears only once the
// file is backed up, the folder button only when the category folder exists.
func cardKeyboard(card docsbot.Card, orig string) *models.InlineKeyboardMarkup {
	return cardKeyboardWith(card, orig, "")
}

// revoked reports a failed sync caused by revoked storage access: retrying cannot
// help until the user reconnects.
func revoked(doc docsbot.Document) bool {
	return doc.InDrive() && doc.SyncStatus == docsbot.SyncFailed && doc.SyncReason == docsbot.SyncReasonRevoked
}

// cardKeyboardWith is cardKeyboard with the consent link of the chosen cloud,
// which replaces "Повторить" on a card whose sync failed because access was
// revoked; without a link such a card has no retry button.
func cardKeyboardWith(card docsbot.Card, orig, reconnectURL string) *models.InlineKeyboardMarkup {
	doc := card.Doc
	// At most two buttons per row, short labels: more are cut off on narrow screens.
	top := []models.InlineKeyboardButton{{Text: btnCardSend, CallbackData: docCB(actSend, doc.ID)}}
	if doc.InDrive() && doc.SyncStatus != docsbot.SyncMissing {
		top = append(top, models.InlineKeyboardButton{Text: btnCardOpen, URL: driveURL(doc.RemoteID)})
	}
	rows := [][]models.InlineKeyboardButton{top}
	if doc.InDrive() {
		switch doc.SyncStatus {
		case docsbot.SyncFailed:
			switch {
			case !revoked(doc):
				rows = append(rows, []models.InlineKeyboardButton{{Text: btnRetryBackup, CallbackData: docCB(actRetrySync, doc.ID)}})
			case reconnectURL != "":
				rows = append(rows, []models.InlineKeyboardButton{{Text: btnReconnect, URL: reconnectURL}})
			}
		case docsbot.SyncMissing:
			rows = append(rows, []models.InlineKeyboardButton{{Text: btnReupload, CallbackData: docCB(actRetry, doc.ID)}})
		}
	}
	if card.CategoryFolderID != "" {
		rows = append(rows, []models.InlineKeyboardButton{{
			Text: fmt.Sprintf(btnOpenFolder, cloudOf(card.Chosen).Loc), URL: folderURL(card.CategoryFolderID),
		}})
	}
	rows = append(rows, []models.InlineKeyboardButton{
		{Text: btnRename, CallbackData: docCB(actRename, doc.ID)},
		{Text: btnChangeCat, CallbackData: docCB(actChangeCat, doc.ID)},
	})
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

func driveURL(fileID string) string {
	return "https://drive.google.com/file/d/" + fileID + "/view"
}

func formatDate(t time.Time) string {
	return t.Format("02.01.2006")
}
