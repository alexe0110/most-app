package telegram

import (
	"cmp"
	"fmt"
	"html"
	"slices"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// uploadState is how far the upload of one document of a batch got. The states
// after uploadDone say why the cloud has no confirmed copy, in the order a
// status message lists them: what the user can mend comes first.
type uploadState int

const (
	uploadRunning uploadState = iota
	uploadDone
	uploadQuota
	uploadRevoked
	uploadUnavailable
	uploadUnclear // the file may have landed or not, and a repeat finds out
	uploadUnknown // the same, but it is for the user to find out
	uploadMissing // the file was there and is gone
	uploadTooLarge
	uploadTelegramOnly
	uploadUnverified // the file is there, in an account that is not known
	uploadOtherAccount
	uploadOtherCloud
)

// uploadStateOf reads the state of a document in the cloud of b, or, with none
// chosen, in the cloud it was uploaded to.
func uploadStateOf(d docsbot.Document, b docsbot.Binding) uploadState {
	switch d.BackupStatus {
	case docsbot.BackupBackedUp:
		return copyState(d, b)
	case docsbot.BackupFailed:
		return failedState(d, b)
	case docsbot.BackupTooLarge:
		return uploadTooLarge
	case docsbot.BackupNone:
		return uploadTelegramOnly
	}
	return uploadRunning
}

// copyState reads the state of a recorded copy. With no cloud chosen there is
// none to compare it with: the copy counts where it is.
func copyState(d docsbot.Document, b docsbot.Binding) uploadState {
	class := b.Copy(d)
	if b.Provider == "" {
		class = docsbot.CopyOwn
	}
	switch class {
	case docsbot.CopyOwn:
		if d.SyncStatus == docsbot.SyncMissing {
			return uploadMissing
		}
		return uploadDone
	case docsbot.CopyUnverified:
		return uploadUnverified
	case docsbot.CopyOtherAccount:
		return uploadOtherAccount
	}
	return uploadOtherCloud
}

// failedState sorts a failed upload by its reason. A separate copy on Yandex
// Disk is stored as a failure but is a confirmed file, unless it is known to be
// in another account; an unknown reason reads as unavailable.
func failedState(d docsbot.Document, b docsbot.Binding) uploadState {
	switch d.BackupReason {
	case docsbot.BackupReasonIndependent:
		switch {
		case b.Provider != "" && b.Provider != docsbot.ProviderYandex:
			return uploadOtherCloud
		case d.BackupAccount != "" && b.Account != "" && d.BackupAccount != b.Account:
			return uploadOtherAccount
		}
		return uploadDone
	case docsbot.BackupReasonManual:
		return uploadUnknown
	case docsbot.BackupReasonUncertain:
		if d.UploadRetryable(b.Provider) {
			return uploadUnclear
		}
		return uploadUnknown
	case docsbot.BackupReasonQuota:
		return uploadQuota
	case docsbot.BackupReasonRevoked:
		return uploadRevoked
	}
	return uploadUnavailable
}

// statusTally is what a batch status message is drawn from.
type statusTally struct {
	// chosen is the cloud the uploads go to and the category folders are in.
	// cloud names it, or, with none chosen, the one all the copies are in.
	chosen docsbot.Provider
	cloud  cloudName
	// finished counts the documents nothing is running for, uploaded those with a
	// confirmed file in the cloud, retryable those the retry button would take.
	total, finished, uploaded, retryable int
	// needsCloud: some uploads could be repeated, but not under this connection,
	// and their reason does not send the user to /settings by itself.
	needsCloud bool
	// saved says where the documents were saved; allSaved is false when one of
	// them is not known to be.
	saved    string
	allSaved bool
	photos   bool // every document is a photo
	// titles holds the uploaded documents per category (unknown categories fold
	// into «Другое»), in upload order.
	titles   map[docsbot.Category][]string
	troubles []trouble
}

// trouble is the documents that did not reach the cloud for one reason.
type trouble struct {
	state  uploadState
	cloud  docsbot.Provider
	titles []string
}

func tallyStatus(docs []docsbot.Document, b docsbot.Binding) statusTally {
	st := statusTally{
		chosen: b.Provider, cloud: cloudOf(cmp.Or(b.Provider, copiesCloud(docs))), total: len(docs), saved: savedText(docs),
		allSaved: !slices.ContainsFunc(docs, func(d docsbot.Document) bool { return d.Status != docsbot.StatusSaved }),
		photos:   onlyPhotos(docs), titles: map[docsbot.Category][]string{},
	}
	for _, d := range docs {
		if d.BackupStatus.Terminal() {
			st.finished++
		}
		state := uploadStateOf(d, b)
		switch {
		case !d.UploadRetryable(b.Provider):
		case b.CanUpload():
			st.retryable++
		case state != uploadRevoked:
			st.needsCloud = true
		}
		title := html.EscapeString(truncateMiddle(d.Title, listTitleRunes))
		switch state {
		case uploadRunning:
		case uploadDone:
			st.uploaded++
			cat := d.Category
			if !cat.Valid() {
				cat = docsbot.CatOther
			}
			st.titles[cat] = append(st.titles[cat], title)
		default:
			st.addTrouble(state, docCloud(d, b.Provider), title)
		}
	}
	slices.SortStableFunc(st.troubles, func(a, b trouble) int { return cmp.Compare(a.state, b.state) })
	return st
}

// copiesCloud is the cloud that holds every recorded copy of docs, "" when there
// is none or they are in several.
func copiesCloud(docs []docsbot.Document) docsbot.Provider {
	var cloud docsbot.Provider
	for _, d := range docs {
		if uploadStateOf(d, docsbot.Binding{}) != uploadDone {
			continue
		}
		p := docCloud(d, "")
		if cloud != "" && p != cloud {
			return ""
		}
		cloud = p
	}
	return cloud
}

// addTrouble files a title under its reason and the cloud the reason names.
func (st *statusTally) addTrouble(state uploadState, cloud docsbot.Provider, title string) {
	i := slices.IndexFunc(st.troubles, func(t trouble) bool { return t.state == state && t.cloud == cloud })
	if i < 0 {
		i = len(st.troubles)
		st.troubles = append(st.troubles, trouble{state: state, cloud: cloud})
	}
	st.troubles[i].titles = append(st.troubles[i].titles, title)
}

// savedText (HTML) says how many of docs are saved and where, "" when none is.
func savedText(docs []docsbot.Document) string {
	saved := slices.DeleteFunc(slices.Clone(docs), func(d docsbot.Document) bool { return d.Status != docsbot.StatusSaved })
	if len(saved) == 0 {
		return ""
	}
	count, label := countText(len(saved), onlyPhotos(saved)), saved[0].Category.Label()
	if slices.ContainsFunc(saved, func(d docsbot.Document) bool { return d.Category.Label() != label }) {
		return fmt.Sprintf(textSavedApart, count)
	}
	if saved[0].Category == docsbot.CatInbox {
		return fmt.Sprintf(textSavedInbox, count)
	}
	return fmt.Sprintf(textSavedIn, count, html.EscapeString(label))
}

func onlyPhotos(docs []docsbot.Document) bool {
	return !slices.ContainsFunc(docs, func(d docsbot.Document) bool { return d.Kind != docsbot.KindPhoto })
}

// countText is «4 фото» or «4 документа».
func countText(n int, photos bool) string {
	if photos {
		return fmt.Sprintf(textCountPhotos, n)
	}
	return fmt.Sprintf("%d %s", n, plural(n, pluralDocumentOne, pluralDocumentFew, pluralDocumentMany))
}
