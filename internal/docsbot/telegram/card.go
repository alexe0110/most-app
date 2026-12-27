package telegram

import (
	"fmt"
	"html"
	"strings"
	"time"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/emoji"
)

// cardText describes one document (HTML):
//
//	🛡 <b>Полис для поездки</b>
//	Страховки · PDF · 2 стр. · 340 КБ
//
//	<blockquote>📅 <b>Действует до 31.12.2027</b>
//	🔔 Напомню 24.12.2027 в 10:00 (Алматы)</blockquote>
//
//	☁️ Telegram · Google Диск
//
// A document without an expiry has no quote.
func cardText(card docsbot.Card) string {
	text := cardHead(card.Doc)
	if card.Reminder != nil {
		text += "\n\n" + expiryQuote(*card.Reminder)
	}
	return text + "\n\n" + storageLine(card)
}

// cardHead (HTML) is what a document is: its title and the facts below it.
func cardHead(doc docsbot.Document) string {
	return cardTitle(doc) + "\n" + html.EscapeString(strings.Join(cardFacts(doc), " · "))
}

// cardTitle (HTML) is a document's title under the icon of its category.
func cardTitle(doc docsbot.Document) string {
	return fmt.Sprintf("%s <b>%s</b>", categoryIcon(doc.Category).Tag(), html.EscapeString(doc.Title))
}

// cardFacts are the details of a saved document: its category, then the file's.
func cardFacts(doc docsbot.Document) []string {
	return append([]string{doc.Category.Label()}, fileFacts(doc)...)
}

// fileFacts are the details of a file: type, pixel size, pages, size in bytes;
// unknown ones are left out.
func fileFacts(doc docsbot.Document) []string {
	var facts []string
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

// storageLine (HTML) says where the document lives right now, naming the
// document's cloud (docCloud), and what is known when something is wrong with
// its copy. The chosen cloud is the one a document not uploaded yet is about.
// The name and the folder of the copy are on a screen of their own (renderCopy).
func storageLine(card docsbot.Card) string {
	doc, cloud := card.Doc, cloudOf(docCloud(card.Doc, card.Chosen))
	switch {
	case doc.InDrive():
		return copyLine(card, cloud)
	case doc.BackupStatus == docsbot.BackupPending || doc.BackupStatus == docsbot.BackupUploading:
		return placeLine(fmt.Sprintf(textStoragePending, cloud.Acc))
	case doc.BackupStatus == docsbot.BackupTooLarge:
		return placeLine(fmt.Sprintf(textStorageTooLarge, docsbot.MaxDriveBytes>>20))
	case doc.BackupStatus != docsbot.BackupFailed:
		return placeLine(textStorageTelegramOnly)
	case doc.BackupReason == docsbot.BackupReasonIndependent && card.OtherAccount:
		return troubleLine(fmt.Sprintf(textStorageInOtherAcc, cloud.Loc))
	case doc.BackupReason == docsbot.BackupReasonIndependent:
		return placeLine(fmt.Sprintf(textStorageInDrive, cloud.Title))
	case doc.BackupReason.Manual():
		text := fmt.Sprintf(textStorageUploadUnknown, cloud.Loc)
		if card.OtherAccount {
			text += " " + textUploadOtherAccount
		}
		return troubleLine(text)
	case doc.BackupReason == docsbot.BackupReasonUncertain && doc.UploadRetryable(card.Chosen):
		return troubleLine(fmt.Sprintf(textStorageUploadUnclear, cloud.Acc) + retryNote(card))
	case doc.BackupReason == docsbot.BackupReasonUncertain:
		return troubleLine(fmt.Sprintf(textStorageUploadUnknown, cloud.Loc))
	}
	return troubleLine(fmt.Sprintf(textStorageFailed, cloud.Acc) + retryNote(card))
}

// retryNote goes after a storage line about an upload to repeat or a lost file: what
// to do first when the connection cannot take it again. It is "" when it can, and
// for a file of another account or cloud: seeing to the chosen one won't help it.
func retryNote(card docsbot.Card) string {
	if card.CanUpload || card.OtherAccount || copyElsewhere(card) {
		return ""
	}
	return " " + textRetryNeedsCloud
}

// needsUser reports a document whose cloud copy the user has to see to, by its
// own state: the upload or an update failed or ended unknown, or the file is
// gone. The card warns about each of them; it also warns about a copy of another
// or an unknown account, which is no fault of the document.
func needsUser(doc docsbot.Document) bool {
	if doc.InDrive() {
		return doc.SyncStatus == docsbot.SyncFailed || doc.SyncStatus == docsbot.SyncMissing
	}
	return doc.BackupStatus == docsbot.BackupFailed && doc.BackupReason != docsbot.BackupReasonIndependent
}

// copyLine is storageLine of a document with a copy recorded in cloud. A copy
// of an account that is unknown or not the connected one is not the bot's to
// follow, so whose it is goes before its sync state.
func copyLine(card docsbot.Card, cloud cloudName) string {
	doc := card.Doc
	switch {
	case card.Unverified:
		return troubleLine(fmt.Sprintf(textStorageUnverified, cloud.Loc))
	case doc.SyncStatus == docsbot.SyncMissing:
		return troubleLine(fmt.Sprintf(textStorageMissing, cloud.Loc) + retryNote(card))
	case card.OtherAccount:
		return troubleLine(fmt.Sprintf(textStorageInOtherAcc, cloud.Loc))
	case doc.SyncStatus == docsbot.SyncPending:
		return placeLine(fmt.Sprintf(textStorageSyncing, cloud.Loc))
	case doc.SyncStatus != docsbot.SyncFailed:
		return placeLine(fmt.Sprintf(textStorageInDrive, cloud.Title))
	}
	switch {
	case doc.SyncReason == docsbot.SyncReasonRevoked:
		return troubleLine(fmt.Sprintf(textStorageSyncRevoked, cloud.Dat, cloud.Account))
	case doc.SyncReason == docsbot.SyncReasonUncertain && !doc.SyncRetryable():
		return troubleLine(fmt.Sprintf(textStorageSyncUnknown, cloud.Loc))
	case doc.SyncReason == docsbot.SyncReasonManual:
		return troubleLine(fmt.Sprintf(textStorageSyncManual, cloud.Loc))
	}
	return troubleLine(fmt.Sprintf(textStorageSyncFailed, cloud.Loc))
}

// placeLine is a storage line that only says where the document is.
func placeLine(text string) string { return emoji.Cloud.Tag() + " " + text }

// troubleLine is a storage line about a copy that needs the user.
func troubleLine(text string) string { return emoji.Warn.Tag() + " " + text }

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

func formatDate(t time.Time) string {
	return t.Format("02.01.2006")
}
