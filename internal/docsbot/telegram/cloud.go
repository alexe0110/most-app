package telegram

import (
	"context"
	"fmt"
	"html"
	"net/url"
	"strings"

	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/yadisk"
)

// cloudName is how the texts name a cloud, in the cases they need, each with its
// preposition: the templates take the whole phrase through %s.
type cloudName struct {
	Title string // «Облако», «Google Диск»: Nom at the start of a sentence
	Nom   string // «Google Диск»: subject, or object without a preposition
	Acc   string // «на Google Диск»: where to (загрузить …)
	Loc   string // «на Google Диске»: where (лежит …)
	// LocTitle is Loc at the start of a sentence.
	LocTitle string
	Dat      string // «к Google Диску»: towards (доступ …)
	Gen      string // «Google Диска»: of (корзина …), no preposition
	// Account is «аккаунт Google», what the cloud is connected to.
	Account string
}

// cloudOf names provider; an empty or unknown one is the plain «облако», for
// the texts that cannot tell which cloud they are about.
func cloudOf(p docsbot.Provider) cloudName {
	switch p {
	case docsbot.ProviderGoogle:
		return cloudName{
			Title: cloudGoogleNom, Nom: cloudGoogleNom, Acc: cloudGoogleAcc, Loc: cloudGoogleLoc,
			LocTitle: cloudGoogleLocTitle, Dat: cloudGoogleDat, Gen: cloudGoogleGen, Account: cloudGoogleAccount,
		}
	case docsbot.ProviderYandex:
		return cloudName{
			Title: cloudYandexNom, Nom: cloudYandexNom, Acc: cloudYandexAcc, Loc: cloudYandexLoc,
			LocTitle: cloudYandexLocTitle, Dat: cloudYandexDat, Gen: cloudYandexGen, Account: cloudYandexAccount,
		}
	}
	return cloudName{
		Title: cloudAnyTitle, Nom: cloudAnyNom, Acc: cloudAnyAcc, Loc: cloudAnyLoc,
		LocTitle: cloudAnyLocTitle, Dat: cloudAnyDat, Gen: cloudAnyGen, Account: cloudAnyAccount,
	}
}

// cloudLinks reports whether the bot can link to a file or a folder in p by its
// id. Yandex Disk gives no owner-only link to a file without publishing it, so a
// Yandex card links to the file's folder by path instead (yandexFolderURL).
func cloudLinks(p docsbot.Provider) bool { return p == docsbot.ProviderGoogle }

// fileURL is the web link to the file id in p, "" when there is none to give.
func fileURL(p docsbot.Provider, id string) string {
	if id == "" || !cloudLinks(p) {
		return ""
	}
	return "https://drive.google.com/file/d/" + id + "/view"
}

// folderURL is the web link to the folder id in p, "" when there is none to give.
func folderURL(p docsbot.Provider, id string) string {
	if id == "" || !cloudLinks(p) {
		return ""
	}
	return "https://drive.google.com/drive/folders/" + id
}

// yandexAppsDir is Yandex Disk's system folder that holds the app folders.
const yandexAppsDir = "Приложения"

// yandexFolderURL is the owner-only web link to the folder that holds the file
// remoteID inside the app folder on Yandex Disk; "" when Yandex is not
// configured (empty appFolder) or remoteID names no folder. It links to the
// folder, not the file: Yandex has no private link to a file short of
// publishing it. The folder comes from remoteID, not the category: after a
// category change the file may still sit in its old folder. The path was
// checked on an account with the Russian interface; other locales may name
// the apps folder differently (unverified).
func yandexFolderURL(appFolder, remoteID string) string {
	folder, ok := yadisk.FolderOf(remoteID)
	if !ok {
		return ""
	}
	return yandexURL(appFolder, strings.Split(folder, "/")...)
}

func yandexURL(appFolder string, folders ...string) string {
	if appFolder == "" {
		return ""
	}
	segs := append([]string{yandexAppsDir, appFolder}, folders...)
	for i, seg := range segs {
		segs[i] = url.PathEscape(seg)
	}
	return "https://disk.yandex.ru/client/disk/" + strings.Join(segs, "/")
}

// yandexFile is a line (HTML) naming the file on Yandex Disk to look for, in full
// so that it can be copied, and its folder; "" for a copy elsewhere or one the
// bot has no name of. An upload that recorded no path may have used the
// document's id for a name.
func yandexFile(doc docsbot.Document) string {
	if docCloud(doc, "") != docsbot.ProviderYandex {
		return ""
	}
	text, name, folder := textYandexFile, string(doc.ID), yadisk.CopiesFolder
	if dir, ok := yadisk.FolderOf(doc.RemoteID); ok {
		name, folder = strings.TrimPrefix(doc.RemoteID, "app:/"+dir+"/"), dir
	} else if doc.BackupReason == docsbot.BackupReasonManual {
		text = textYandexFileMaybe
	} else if doc.BackupReason != docsbot.BackupReasonIndependent {
		return ""
	}
	return "\n" + fmt.Sprintf(text, html.EscapeString(name), html.EscapeString(folder))
}

// deletedRemoteText (HTML) tells where a deleted document's file stayed. A
// Yandex file is never changed, whoever holds it.
func deletedRemoteText(d docsbot.Deleted) string {
	text := fmt.Sprintf(textDeletedRemoteKept, cloudOf(d.Provider).Loc)
	switch {
	case d.Unconfirmed:
		return trashUnconfirmedText(d.Provider)
	case d.Provider == docsbot.ProviderYandex:
		text = textDeletedYandex
	case d.OtherAccount:
		text = fmt.Sprintf(textDeletedOtherAccount, cloudOf(d.Provider).Loc)
	}
	return iconTrash.tag() + " " + text
}

// trashUnconfirmedText (HTML) is about a file in p that may still be there after
// its document was deleted.
func trashUnconfirmedText(p docsbot.Provider) string {
	return iconWarn.tag() + " " + fmt.Sprintf(textTrashUnconfirmed, cloudOf(p).Loc)
}

func deletedRemoteKeyboard(provider docsbot.Provider, appFolder string, keyboard *models.InlineKeyboardMarkup) *models.InlineKeyboardMarkup {
	url := yandexURL(appFolder)
	if provider != docsbot.ProviderYandex || url == "" {
		return keyboard
	}
	if keyboard == nil {
		keyboard = &models.InlineKeyboardMarkup{}
	}
	keyboard.InlineKeyboard = append(keyboard.InlineKeyboard, []models.InlineKeyboardButton{{Text: btnCardOpenFolder, URL: url}})
	return keyboard
}

// docCloud is the cloud a document is about: the one its file was uploaded to,
// else chosen, where its upload goes. An upload of unknown outcome that did not
// record its cloud has none: the user may have chosen another one since.
func docCloud(doc docsbot.Document, chosen docsbot.Provider) docsbot.Provider {
	switch {
	case doc.BackupReason == docsbot.BackupReasonManual || doc.BackupReason == docsbot.BackupReasonIndependent:
		return docsbot.ProviderYandex
	case doc.BackupProvider != "" || doc.BackupReason == docsbot.BackupReasonUncertain:
		return doc.BackupProvider
	}
	return chosen
}

// chosenCloud is the user's chosen cloud for a text that names it. A failed
// lookup is logged and names no cloud: the text reads «облако» instead.
func (d *docs) chosenCloud(ctx context.Context, user docsbot.UserID) docsbot.Provider {
	p, err := d.svc.ChosenStorage(ctx, user)
	if err != nil {
		d.log.WarnContext(ctx, "chosen storage", "err", err, "user_id", user)
		return ""
	}
	return p
}
