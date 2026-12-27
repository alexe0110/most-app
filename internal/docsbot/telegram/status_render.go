package telegram

import (
	"fmt"
	"html"
	"math"
	"strings"
	"unicode/utf16"

	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/emoji"
)

// statusTextLimit is Telegram's cap on a message text. It is measured in UTF-16
// code units after entity parsing; the HTML length below is a safe upper bound.
const statusTextLimit = 4096

// statusBarSegments is the width of the progress bar of a batch status message.
const statusBarSegments = 7

// statusCut is how many titles a status message names: per reason for documents
// that did not reach the cloud, per category for uploaded ones.
type statusCut struct{ troubles, uploaded int }

const (
	allTitles    = math.MaxInt
	noCategories = -1 // not even the category lines
)

// statusCuts are tried in turn until the message fits statusTextLimit: what went
// wrong is worth more than the list of what did not.
var statusCuts = []statusCut{
	{allTitles, 10}, {allTitles, 5}, {allTitles, 3}, {allTitles, 1}, {allTitles, 0},
	{20, 0}, {10, 0}, {5, 0}, {1, 0}, {1, noCategories},
}

// renderStatusMessage draws a status message (HTML) according to its kind: a
// live card for one document, or, for a batch or a transfer, one common view:
// how far it got, what did not reach the cloud and why, then the uploaded
// documents by category. yandexFolder and orig are as in cardView.
func renderStatusMessage(v docsbot.StatusView, yandexFolder, orig string) (string, *models.InlineKeyboardMarkup) {
	sm, lines := v.Message, v.Lines
	if sm.Kind == docsbot.StatusSingle && len(lines) == 1 {
		return renderSingleStatus(v, yandexFolder, orig)
	}
	st := tallyStatus(lines, v.Binding())
	if sm.Kind == docsbot.StatusTransfer {
		st.saved = "" // these were saved before, some of them long ago
	}
	var text string
	for _, cut := range statusCuts {
		text = statusText(st, v.FolderByCat, cut)
		if utf16Len(text) <= statusTextLimit {
			break
		}
	}
	return text, statusKeyboard(sm.ID, st)
}

func (st statusTally) over() bool { return st.finished == st.total }

// statusText assembles the message with the titles cut allows.
func statusText(st statusTally, folderByCat map[docsbot.Category]string, cut statusCut) string {
	parts := []string{statusHeader(st)}
	for _, t := range st.troubles {
		parts = append(parts, troubleBlock(t, st.photos, cut.troubles))
	}
	if st.needsCloud {
		parts = append(parts, textRetryNeedsCloud)
	}
	if st.over() && st.uploaded == st.total {
		cut.uploaded = min(cut.uploaded, 0) // all is well: the categories are enough
	}
	var categories []string
	for _, cat := range docsbot.KnownCategories() {
		if titles := st.titles[cat]; len(titles) > 0 && cut.uploaded != noCategories {
			categories = append(categories, categoryBlock(cat, titles, folderURL(st.chosen, folderByCat[cat])))
			if cut.uploaded > 0 {
				list := strings.Join(titleLines(titles, st.photos, cut.uploaded), "\n")
				categories = append(categories, "<blockquote expandable>"+list+"</blockquote>")
			}
		}
	}
	if len(categories) > 0 {
		parts = append(parts, strings.Join(categories, "\n"))
	}
	return strings.Join(parts, "\n\n")
}

// statusHeader says how many documents have a confirmed file in the cloud: a
// failed or an unclear upload is over, but it is not one of them.
func statusHeader(st statusTally) string {
	icon := emoji.Cloud.Tag() + " "
	switch {
	case st.total == 0:
		return textStatusEmpty
	case !st.over():
		lines := []string{icon + fmt.Sprintf(textStatusRunning, st.cloud.Acc), ""}
		if st.saved != "" {
			lines = append(lines, st.saved)
		}
		lines = append(lines, fmt.Sprintf(textStatusProgress, st.uploaded, st.total), progressBar(st.uploaded, st.total))
		return strings.Join(lines, "\n")
	case st.uploaded == st.total:
		return icon + fmt.Sprintf(textStatusDone, countText(st.total, st.photos), st.cloud.Acc)
	}
	text := icon + fmt.Sprintf(textStatusPartial, st.cloud.LocTitle, st.uploaded, st.total)
	switch {
	case !st.allSaved:
		return text
	case st.total == 1:
		return text + "\n" + textStatusOneInTelegram
	}
	return text + "\n" + fmt.Sprintf(textStatusAllInTelegram, countText(st.total, st.photos))
}

// progressBar draws done/total as filled and empty segments; it is full only when done == total.
func progressBar(done, total int) string {
	filled := done * statusBarSegments / total
	return strings.Repeat("▰", filled) + strings.Repeat("▱", statusBarSegments-filled)
}

// troubleBlock names the documents of t, at most limit of them, and says what is
// known and what to do. A lone document is named in the heading.
func troubleBlock(t trouble, photos bool, limit int) string {
	label, reason := troubleTexts(t)
	subject := "«" + t.titles[0] + "»"
	var lines []string
	if n := len(t.titles); n > 1 {
		subject, lines = countText(n, photos), titleLines(t.titles, photos, limit)
	}
	lines = append([]string{"<b>" + label + " " + subject + "</b>"}, lines...)
	if reason != "" {
		lines = append(lines, reason)
	}
	return strings.Join(lines, "\n")
}

// troubleTexts is what happened to the documents of t, to go before their name
// or number, and the reason, "" when there is nothing to add.
func troubleTexts(t trouble) (label, reason string) {
	cloud := cloudOf(t.cloud)
	switch t.state {
	case uploadQuota:
		return textTroubleFailed, fmt.Sprintf(textReasonQuota, cloud.LocTitle)
	case uploadRevoked:
		return textTroubleFailed, fmt.Sprintf(textReasonRevoked, cloud.Dat)
	case uploadUnavailable:
		return textTroubleFailed, textReasonUnavailable
	case uploadUnclear:
		return textTroubleUnknown, fmt.Sprintf(textReasonUnclear, cloud.Loc)
	case uploadUnknown:
		return textTroubleUnknown, fmt.Sprintf(textReasonUnknown, cloud.Loc)
	case uploadMissing:
		return fmt.Sprintf(textTroubleMissing, cloud.Loc), textCheckMissingHint
	case uploadTooLarge:
		return textTroubleTelegram, fmt.Sprintf(textReasonTooLarge, docsbot.MaxDriveBytes>>20)
	case uploadTelegramOnly:
		return textTroubleTelegram, ""
	case uploadUnverified:
		return textTroubleUnverified, ""
	case uploadOtherAccount:
		return textTroubleOtherAccount, ""
	}
	return textTroubleOtherCloud, ""
}

// titleLines is a line per title, at most limit of them, then how many are not shown.
func titleLines(titles []string, photos bool, limit int) []string {
	shown := titles[:min(len(titles), limit)]
	lines := make([]string, 0, len(shown)+1)
	for _, title := range shown {
		lines = append(lines, "• "+title)
	}
	if hidden := len(titles) - len(shown); hidden > 0 {
		lines = append(lines, fmt.Sprintf(textStatusMore, countText(hidden, photos)))
	}
	return lines
}

// categoryBlock is «📁 Label · K», K uploaded documents; the label links to the
// cloud folder when its URL is known.
func categoryBlock(cat docsbot.Category, titles []string, folderURL string) string {
	label := html.EscapeString(cat.Label())
	if folderURL != "" {
		label = fmt.Sprintf(`<a href="%s">%s</a>`, html.EscapeString(folderURL), label)
	}
	return emoji.Folder.Tag() + " " + fmt.Sprintf(textStatusCategory, label, len(titles))
}

// statusKeyboard offers to repeat the uploads that may be repeated, as many as
// Service.RetryStatusFailed would take, and the documents once the batch is
// over; nil when neither applies.
func statusKeyboard(id docsbot.StatusMessageID, st statusTally) *models.InlineKeyboardMarkup {
	var rows [][]models.InlineKeyboardButton
	if st.retryable > 0 {
		rows = append(rows, []models.InlineKeyboardButton{{
			Text:         fmt.Sprintf("%s (%d)", btnRetryUpload, st.retryable),
			CallbackData: docCB(actRetryBatch, "", string(id)),
		}})
	}
	if st.over() {
		rows = append(rows, myDocsKeyboard().InlineKeyboard...)
	}
	if len(rows) == 0 {
		return nil
	}
	return &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

// utf16Len is the length of s in UTF-16 code units, the way Telegram counts text.
func utf16Len(s string) int { return len(utf16.Encode([]rune(s))) }

// renderSingleStatus draws the one uploading document of v as a card with a live
// storage line and, once the upload failed, its retry; yandexFolder
// and orig are as in cardView.
func renderSingleStatus(v docsbot.StatusView, yandexFolder, orig string) (string, *models.InlineKeyboardMarkup) {
	card := v.Card(v.Lines[0])
	return cardText(card), cardView{card: card, orig: orig, status: v.Message.ID, yandexFolder: yandexFolder}.keyboard()
}
