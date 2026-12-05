package telegram

import (
	"context"

	"github.com/alexe0110/most-app/internal/docsbot"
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

// cloudLinks reports whether the bot can link to a file or a folder in p: the
// web link of each is built from its id. TODO(#73): Yandex Disk has no confirmed
// owner-only link format yet, so its files and folders get no "Открыть" buttons.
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
