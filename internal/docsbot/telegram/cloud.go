package telegram

import (
	"context"
	"net/url"
	"strings"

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
	Dat   string // «к Google Диску»: towards (доступ …)
}

// cloudOf names provider; an empty or unknown one is the plain «облако», for
// the texts that cannot tell which cloud they are about.
func cloudOf(p docsbot.Provider) cloudName {
	switch p {
	case docsbot.ProviderGoogle:
		return cloudName{Title: cloudGoogleNom, Nom: cloudGoogleNom, Acc: cloudGoogleAcc, Loc: cloudGoogleLoc, Dat: cloudGoogleDat}
	case docsbot.ProviderYandex:
		return cloudName{Title: cloudYandexNom, Nom: cloudYandexNom, Acc: cloudYandexAcc, Loc: cloudYandexLoc, Dat: cloudYandexDat}
	}
	return cloudName{Title: cloudAnyTitle, Nom: cloudAnyNom, Acc: cloudAnyAcc, Loc: cloudAnyLoc, Dat: cloudAnyDat}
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
	if appFolder == "" || !ok {
		return ""
	}
	segs := append([]string{yandexAppsDir, appFolder}, strings.Split(folder, "/")...)
	for i, seg := range segs {
		segs[i] = url.PathEscape(seg)
	}
	return "https://disk.yandex.ru/client/disk/" + strings.Join(segs, "/")
}

// trashKeeps30Days reports whether a file the bot trashes in provider can be
// restored for 30 days. TODO(#73): Yandex Disk's trash period is not confirmed.
func trashKeeps30Days(p docsbot.Provider) bool { return p == docsbot.ProviderGoogle }

// docCloud is the cloud a document is about: the one its file was uploaded to,
// else chosen, where its upload goes.
func docCloud(doc docsbot.Document, chosen docsbot.Provider) docsbot.Provider {
	if doc.BackupProvider != "" {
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
