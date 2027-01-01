package telegram

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/google/uuid"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// cbPrefix tags every inline button the docs feature owns, keeping it clear of
// the album PDF buttons ("conv:", see the converter package).
const cbPrefix = "d:"

// Callback actions. Data is "d:<action>" or "d:<action>:<docID>[:<arg>]".
const (
	actCategory       = "cat" // pick a category for a new document
	actCategoryGroup  = "ga"  // pick a category for a whole album: d:ga:<docID>:<slug>
	actGroupPick      = "gpk" // album choice -> category picker: d:gpk:<docID>
	actPDFName        = "pn"  // ask for the name of an album's PDF: d:pn:<docID>:<token>, docID is any photo
	actPDFNameCancel  = "pnc" // back to the album choice: d:pnc:<docID>:<token>
	actSetCategory    = "sc"  // change an existing document's category
	actChangeCat      = "chc" // show the category picker for a card
	actCardBack       = "cb"  // back to the card from a screen in its place: d:cb:<docID>
	actSend           = "snd" // resend the original file
	actMore           = "m"   // the card's «Ещё»: d:m:<docID>
	actCopy           = "cp"  // name and folder of the copy: d:cp:<docID> from «Ещё», d:cp:<docID>:c from the card
	actRename         = "rn"  // ask for a new title: the card message becomes the prompt
	actRenameCancel   = "rnc" // cancel the text prompt (title or expiry date): d:rnc:<docID>
	actDeleteAsk      = "del" // ask to confirm deletion
	actDeleteYes      = "dy"  // confirm deletion
	actDeleteNo       = "dn"  // cancel deletion
	actListCat        = "lc"  // open a category page: d:lc:<slug>:<page>
	actListBack       = "lb"  // back to the category list
	actTransfer       = "tr"  // transfer saved documents to the cloud
	actTransferYes    = "try" // confirm the transfer offer
	actTransferNo     = "trn" // decline the transfer offer
	actRetry          = "rt"  // retry a failed backup: d:rt:<docID>
	actRetrySync      = "rs"  // retry a failed cloud sync: d:rs:<docID>
	actDisconnectAsk  = "dca" // ask to confirm disconnecting the chosen cloud
	actDisconnect     = "dc"  // disconnect the chosen cloud
	actDisconnectNo   = "dcn" // keep the cloud, back to the settings
	actConnectAsk     = "cna" // show the screen before a cloud's consent page: d:cna:<provider>
	actConnectNo      = "cnc" // decline that screen
	actRetryAll       = "rta" // retry every failed backup
	actExport         = "exp" // resend all documents: d:exp from the delete-data prompt, d:exp:s from the settings
	actExportRetry    = "exr" // retry from the stored checkpoint
	actExportSkip     = "exs" // skip the definitively rejected document
	actExportMore     = "exm" // resend the next page: d:exm:<docID>:<created_at, unix µs, base36>
	actDeleteData     = "dd"  // start the delete-all-data confirmation
	actDeleteDataNo   = "ddn" // cancel it
	actRetryBatch     = "rsm" // retry failed docs in a status message: d:rsm:<smID>
	actOpenCard       = "oc"  // open a card: d:oc:<docID>[:<l:<cat>:<page>|s:<page>|u>]
	actReminder       = "rm"  // the card's expiry: reminder screen, or the date prompt without one: d:rm:<docID>
	actReminderDate   = "rmd" // ask for a new expiry date: d:rmd:<docID>
	actReminderLeads  = "rml" // choose when to remind: d:rml:<docID>:<yyyymmdd>
	actReminderSet    = "rms" // save the reminder: d:rms:<docID>:<yyyymmdd>:<lead days>
	actReminderDelete = "rmx" // delete the reminder: d:rmx:<docID>
	actUpcoming       = "rmu" // the upcoming expiries page
	actSearchBack     = "sb"  // a page of the search the message answers: d:sb[:<page>]
	actInline         = "inl" // switch inline mode: d:inl:<1|0> is the wanted state
	actFeedback       = "fb"  // start feedback: d:fb:s from the settings, d:fb:h from the help, d:fb:e:<scenario>:<unix> under an error
	actFeedbackCancel = "fbx" // leave the feedback mode
	actCheckCopies    = "ck"  // check cloud copies: d:ck from the start, d:ck:<uuid64>:<µs>:<provider>:<generation> after
	actCheckStop      = "cks" // stop the running copy check
	actSettings       = "st"  // show the settings in place of the message: d:st, or a section d:st:<c|d|i>
	actHelp           = "h"   // show the help in place of the message: d:h, or a topic d:h:<topic>
	actTools          = "tl"  // the offer of Most Tools: d:tl:<entry>
	actToolsClose     = "tlx" // close the offer: on messages sent while /convert was a dialogue above it
	actNoop           = "noop"
)

// callbackData is the parsed data of an inline button: "d:<action>" plus, for the
// actions that carry one, ":<docID>", plus ":<arg>" for each argument. Telegram
// limits the data to 64 bytes, so it holds ids and short tokens only.
type callbackData struct {
	action string
	docID  docsbot.DocumentID
	args   []string
}

// carriesDocID reports whether the third segment of the action's data is a
// document id; for every other action it is the first argument.
func carriesDocID(action string) bool {
	switch action {
	case actCategory, actCategoryGroup, actGroupPick, actPDFName, actPDFNameCancel,
		actSetCategory, actChangeCat, actCardBack, actSend, actMore, actCopy, actRename, actRenameCancel,
		actDeleteAsk, actDeleteYes, actDeleteNo, actOpenCard,
		actRetry, actRetrySync, actExportMore, actCheckCopies,
		actReminder, actReminderDate, actReminderLeads, actReminderSet, actReminderDelete:
		return true
	}
	return false
}

// parseCallback splits button data of the docs feature; false when it is not.
// The parts are not validated: a handler refuses what it cannot use.
func parseCallback(data string) (callbackData, bool) {
	if !strings.HasPrefix(data, cbPrefix) {
		return callbackData{}, false
	}
	segs := strings.Split(strings.TrimPrefix(data, cbPrefix), ":")
	cd := callbackData{action: segs[0]}
	rest := segs[1:]
	if carriesDocID(cd.action) && len(rest) > 0 {
		cd.docID, rest = docsbot.DocumentID(rest[0]), rest[1:]
	}
	if len(rest) > 0 {
		cd.args = rest
	}
	return cd, true
}

// String is the inverse of parseCallback for data that has something after the
// action. An action that carries a document id writes its segment, even an empty
// one, when arguments follow, so they keep their position. Data whose only
// segment after the action is an empty id ("d:oc:") comes back without it.
func (c callbackData) String() string {
	var sb strings.Builder
	sb.WriteString(cbPrefix)
	sb.WriteString(c.action)
	if c.docID != "" || (len(c.args) > 0 && carriesDocID(c.action)) {
		sb.WriteString(":" + string(c.docID))
	}
	for _, a := range c.args {
		sb.WriteString(":" + a)
	}
	return sb.String()
}

// category reads the category slug, the first argument of the data; false when it
// is missing or names no category.
func (c callbackData) category() (docsbot.Category, bool) {
	if len(c.args) < 1 {
		return "", false
	}
	return docsbot.ParseCategory(c.args[0])
}

// section reads the settings section, the first argument of the data; anything
// else is the first screen.
func (c callbackData) section() settingsSection {
	if len(c.args) > 0 {
		switch s := settingsSection(c.args[0]); s {
		case settingsCloud, settingsData, settingsInline:
			return s
		}
	}
	return settingsMain
}

// press is one inline-button press, read once from the update so that handlers
// neither re-parse the data nor reach into the Telegram models.
type press struct {
	queryID string
	tgUser  int64          // Telegram user id: the key of every per-user memory
	user    docsbot.UserID // internal id the auth middleware put in ctx
	hasUser bool
	chatID  int64
	msgID   int
	// hasMsg is false when Telegram no longer gives the message (too old); then
	// chatID and msgID are zero and msg is nil.
	hasMsg bool
	msg    *models.Message
	data   callbackData
}

func newPress(ctx context.Context, q *models.CallbackQuery) press {
	user, hasUser := userID(ctx)
	data, _ := parseCallback(q.Data) // the zero data matches no action
	p := press{queryID: q.ID, tgUser: q.From.ID, user: user, hasUser: hasUser, data: data}
	if m := q.Message.Message; m != nil {
		p.chatID, p.msgID, p.hasMsg, p.msg = m.Chat.ID, m.ID, true, m
	}
	return p
}

// at is the message the button is on, as the key of where its card was opened from.
func (p press) at() originKey { return originKey{p.chatID, p.msgID} }

// onButton reports that the message had the pressed button when Telegram took
// the press. A client may press a button the message has lost since.
func (p press) onButton() bool {
	if p.msg == nil || p.msg.ReplyMarkup == nil {
		return false
	}
	for _, row := range p.msg.ReplyMarkup.InlineKeyboard {
		for _, btn := range row {
			if data, ok := parseCallback(btn.CallbackData); ok && data.String() == p.data.String() {
				return true
			}
		}
	}
	return false
}

// docCB builds the data of a docs button; id is "" for an action without one.
func docCB(action string, id docsbot.DocumentID, args ...string) string {
	return callbackData{action: action, docID: id, args: args}.String()
}

// exportMoreCB is the data of the "send more" button: the export cursor.
func exportMoreCB(c docsbot.ExportCursor) string { return cursorCB(actExportMore, c) }

// cursorCB is the data of a button that continues a keyset listing: the last
// document's id and created_at in base-36 microseconds (Postgres keeps
// microseconds, so the cursor is exact). Worst case: 55 bytes for "exm".
func cursorCB(action string, c docsbot.ExportCursor) string {
	return docCB(action, c.ID, strconv.FormatInt(c.CreatedAt.UnixMicro(), 36))
}

// The time of an export cursor lies in years 1970-9999: cursorUntil is
// 10000-01-01 in Unix microseconds (a constant, as time.Date cannot be one).
// Anything outside is a garbled button.
const cursorUntil = 253402300800000000

// uuidLen is the length of a canonical UUID; uuid.Validate alone also takes
// the braced and urn forms, which no button carries.
const uuidLen = 36

// exportCursor reads the cursor of cursorCB, "d:<action>:<docID>:<µs>"; false when malformed:
// the id is not a canonical UUID or the time is out of range.
func (c callbackData) exportCursor() (docsbot.ExportCursor, bool) {
	if len(c.docID) != uuidLen || uuid.Validate(string(c.docID)) != nil || len(c.args) != 1 {
		return docsbot.ExportCursor{}, false
	}
	us, err := strconv.ParseInt(c.args[0], 36, 64)
	if err != nil || us < 0 || us >= cursorUntil {
		return docsbot.ExportCursor{}, false
	}
	return docsbot.ExportCursor{CreatedAt: time.UnixMicro(us).UTC(), ID: c.docID}, true
}

// searchCB re-runs the user's remembered search at a page; the query itself
// never goes into button data.
func searchCB(page int) string { return docCB(actSearchBack, "", strconv.Itoa(page)) }

// backFromOrig is the callback of the card's «К списку» button for an origin token:
// the category page for "l:<cat>:<page>", the last search's page for
// "s:<page>" (the first for a bare "s" of an older card), the upcoming
// expiries for "u", "" otherwise.
func backFromOrig(orig string) string {
	switch {
	case strings.HasPrefix(orig, "l:"):
		return docCB(actListCat, "", strings.Split(orig, ":")[1:]...)
	case orig == "s" || strings.HasPrefix(orig, "s:"):
		return docCB(actSearchBack, "", strings.Split(orig, ":")[1:]...)
	case orig == "u":
		return docCB(actUpcoming, "")
	}
	return ""
}

// dateArg is an expiry date in button data: yyyymmdd.
func dateArg(d docsbot.Date) string {
	return fmt.Sprintf("%04d%02d%02d", d.Year, int(d.Month), d.Day)
}

// reminderDate reads the date of dateArg that follows the document id; false
// when it is missing, malformed or not on the calendar.
func (c callbackData) reminderDate() (docsbot.Date, bool) {
	if len(c.args) < 1 || len(c.args[0]) != len("20060102") {
		return docsbot.Date{}, false
	}
	n, err := strconv.Atoi(c.args[0])
	if err != nil || n < 0 {
		return docsbot.Date{}, false
	}
	return docsbot.NewDate(n/10000, time.Month(n/100%100), n%100)
}

// reminderLead reads the lead days that follow the date; false when missing or
// not a number. Whether the lead is offered is the domain's to decide.
func (c callbackData) reminderLead() (int, bool) {
	if len(c.args) < 2 {
		return 0, false
	}
	lead, err := strconv.Atoi(c.args[1])
	return lead, err == nil
}
