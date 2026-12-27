package telegram

import (
	"context"
	"fmt"
	"html"
	"strings"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/emoji"
	"github.com/alexe0110/most-app/internal/platform/yadisk"
)

// copyFromCard is the argument of an actCopy button on the card itself: the
// screen then leads back to the card, otherwise to «Ещё».
const copyFromCard = "c"

// copyFile is where the document's copy on Yandex Disk is, or may be when the
// upload's outcome is unknown, as the upload recorded it; false when there is no
// such record or the file is known to be gone. It never guesses by the title or
// the category: the copy does not follow them.
func copyFile(doc docsbot.Document) (folder, name string, ok bool) {
	kept := doc.InDrive() && doc.SyncStatus != docsbot.SyncMissing
	attempted := doc.BackupReason == docsbot.BackupReasonManual || doc.BackupReason == docsbot.BackupReasonIndependent
	if docCloud(doc, "") != docsbot.ProviderYandex || !kept && !attempted {
		return "", "", false
	}
	folder, ok = yadisk.FolderOf(doc.RemoteID)
	if !ok {
		return "", "", false
	}
	return folder, doc.RemoteID[strings.LastIndexByte(doc.RemoteID, '/')+1:], true
}

// findCopyButton leads from the card straight to the copy's name and folder when
// the card asks to check the copy by hand (storageLine); false when it does not
// or there is nothing to show.
func findCopyButton(card docsbot.Card) (models.InlineKeyboardButton, bool) {
	doc := card.Doc
	// The line about another account stands in for the one about the sync.
	unsynced := !card.OtherAccount && doc.SyncStatus == docsbot.SyncFailed &&
		(doc.SyncReason == docsbot.SyncReasonUncertain || doc.SyncReason == docsbot.SyncReasonManual)
	byHand := doc.BackupReason == docsbot.BackupReasonManual || doc.InDrive() && (card.Unverified || unsynced)
	_, _, ok := copyFile(doc)
	return models.InlineKeyboardButton{Text: btnFindCopy, CallbackData: docCB(actCopy, doc.ID, copyFromCard)}, byHand && ok
}

// renderCopy is the screen with the name and the folder of a document's copy on
// Yandex Disk (HTML), opened from the card or from «Ещё»; false when they are
// not known (copyFile).
func renderCopy(card docsbot.Card, yandexFolder string, fromCard bool) (string, *models.InlineKeyboardMarkup, bool) {
	doc := card.Doc
	folder, name, ok := copyFile(doc)
	if !ok {
		return "", nil, false
	}
	var rows [][]models.InlineKeyboardButton
	if open, ok := openButton(doc, yandexFolder); ok {
		rows = append(rows, []models.InlineKeyboardButton{open})
	}
	toCard := docCB(actCardBack, doc.ID)
	if fromCard {
		rows = append(rows, []models.InlineKeyboardButton{{Text: btnBack, CallbackData: toCard}})
	} else {
		rows = append(rows, []models.InlineKeyboardButton{
			{Text: btnBack, CallbackData: docCB(actMore, doc.ID)},
			{Text: btnToCard, CallbackData: toCard},
		})
	}
	file := fmt.Sprintf(textCopyFile, html.EscapeString(folder), html.EscapeString(name))
	return copyNotes(card) + file + "\n\n" + copyConsequence(doc), &models.InlineKeyboardMarkup{InlineKeyboard: rows}, true
}

// copyNotes (HTML) is the title of the copy's screen and what is not certain
// about the copy, up to the file.
func copyNotes(card docsbot.Card) string {
	doc, cloud := card.Doc, cloudOf(docsbot.ProviderYandex)
	unknown := doc.BackupReason == docsbot.BackupReasonManual
	title := textCopyTitle
	var notes []string
	if unknown {
		title = textCopyTitleUnknown
		notes = append(notes, textCopyMaybe)
	}
	syncNote := ""
	if doc.SyncStatus == docsbot.SyncFailed {
		switch doc.SyncReason {
		case docsbot.SyncReasonUncertain:
			syncNote = textCopyChangeUnknown
		case docsbot.SyncReasonManual:
			syncNote = textCopyUnmatched
		}
	}
	if syncNote != "" {
		notes = append(notes, syncNote)
	}
	switch {
	case card.Unverified && syncNote != "": // it asks to check the file already
		notes = append(notes, textCopyUnverified)
	case card.Unverified:
		notes = append(notes, textCopyUnverified+" "+textCopyCheck)
	case card.OtherAccount && unknown:
		notes = append(notes, textUploadOtherAccount)
	case card.OtherAccount:
		notes = append(notes, textCopyOtherAccount)
	}
	text := emoji.Cloud.Tag() + " " + fmt.Sprintf(title, cloud.Loc) + "\n\n"
	if len(notes) > 0 {
		text += strings.Join(notes, "\n") + "\n\n"
	}
	return text
}

// copyConsequence says that changes in the bot do not reach the copy.
func copyConsequence(doc docsbot.Document) string {
	if doc.BackupReason == docsbot.BackupReasonManual {
		return textCopyKeptMaybe
	}
	return fmt.Sprintf(textCopyKept, cloudOf(docsbot.ProviderYandex).Loc)
}

// onCopy turns the card or «Ещё» into the screen about the document's copy. On a
// stale button, with nothing to show any more, the card itself comes back.
func (d *docs) onCopy(ctx context.Context, b *bot.Bot, p press) {
	if p.data.docID == "" || !p.hasMsg {
		return
	}
	card, ok := d.loadCard(ctx, b, p, p.data.docID)
	if !ok {
		return
	}
	fromCard := len(p.data.args) > 0 && p.data.args[0] == copyFromCard
	text, kb, ok := renderCopy(card, d.yandexFolder, fromCard)
	if !ok {
		d.showCard(ctx, b, p.at(), card, "")
		return
	}
	d.out(b).Edit(ctx, p.chatID, p.msgID, text, kb)
}
