package telegram

import (
	"time"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// TTLs of the in-memory stores. All of them are memory only: a restart empties
// them, and each user of a store tolerates that (see its comment).
const (
	renameTTL   = 5 * time.Minute
	originTTL   = 30 * time.Minute
	confirmTTL  = 2 * time.Minute
	settingsTTL = 24 * time.Hour // the user may take a while on Google's consent screen
	// copyCheckTTL outlives the handler that runs a check: besides the page
	// (docsbot.CopyCheckBudget) it answers, edits and reads the binding outside
	// that budget, and only the handler timeout bounds all of it. The handler
	// releases the entry itself when it ends; the TTL only covers a lost release.
	copyCheckTTL = tg.HandlerTimeout
)

// renameEntry is a text prompt the user armed: on a card for a new title, or with
// expiry for an expiry date; on the choice about an album for the name of its PDF. It
// holds the document and the message that shows the prompt and then the result. One
// map keeps them all, so a user waits for one text at a time and a redraw that ends
// one prompt ends any. A stale arm (older than renameTTL) is ignored.
type renameEntry struct {
	id     docsbot.DocumentID
	chat   int64
	msg    int
	expiry bool
	// album is the token of the offered album whose PDF gets the name; id is then any
	// of its photos. "" for a prompt about a document.
	album string
}

// at is the message with the prompt.
func (e renameEntry) at() originKey { return originKey{e.chat, e.msg} }

// copyCheckRun is a user's running copy check: its stop and the token that
// tells it from a later check of the same user. Losing it on restart is
// harmless: the check died with the process, and a stale «Остановить» shows the
// cloud section of the settings.
type copyCheckRun struct {
	stop  func()
	token string
}

// originKey is a card message; its origin is where the card was opened from (a
// list page "l:<cat>:<page>", the search "s", or nowhere ""), so edits of the card
// keep its «К списку». Losing it after originTTL only loses the way back. A search
// needs its query for that, so searches has the same key and the same TTL.
type originKey struct {
	chat int64
	msg  int
}

// dropRenamesOn forgets every rename armed on that message, whoever armed it. A
// message that is redrawn (a status message) no longer shows the prompt.
func dropRenamesOn(m *tg.TTLMap[int64, renameEntry], chat int64, msg int) {
	m.DeleteFunc(func(_ int64, e renameEntry) bool { return e.chat == chat && e.msg == msg })
}

// dropRename forgets the user's rename if it is armed on that message, and reports
// that; one armed on another message (a newer prompt) is left alone.
func dropRename(m *tg.TTLMap[int64, renameEntry], user, chat int64, msg int) bool {
	_, armed := m.TakeIf(user, func(e renameEntry) bool { return e.chat == chat && e.msg == msg })
	return armed
}

// settingsMsg is a chat's settings message and the section it shows, so that the
// return from the consent page redraws what the user was looking at. Losing it on
// restart is harmless: the message stays as it is, and its buttons work.
type settingsMsg struct {
	id      int
	section settingsSection
}

// forgetSettings drops the chat's settings message if it is msg: that message
// stopped being the settings screen. A newer settings message is left alone.
func forgetSettings(m *tg.TTLMap[int64, settingsMsg], chat int64, msg int) {
	m.DeleteFunc(func(c int64, s settingsMsg) bool { return c == chat && s.id == msg })
}

// Renames is the rename state shared by the docs handlers and the Notifier: the
// worker redraws status messages, and a redraw ends a rename prompt shown on one.
type Renames struct {
	m *tg.TTLMap[int64, renameEntry]
}

// NewRenames makes the shared rename state; pass it to Register (WithRenames) and
// to NewNotifier (WithNotifierRenames).
func NewRenames() *Renames {
	return &Renames{m: tg.NewTTLMap[int64, renameEntry](renameTTL, tg.MaxStoreEntries, time.Now)}
}

// Origins is where cards were opened from, shared by the docs handlers and the
// Notifier: the worker redraws the card a retried upload is shown on.
type Origins struct {
	m *tg.TTLMap[originKey, string]
}

// NewOrigins makes the shared origins; pass it to Register (WithOrigins) and to
// NewNotifier (WithNotifierOrigins).
func NewOrigins() *Origins {
	return &Origins{m: tg.NewTTLMap[originKey, string](originTTL, tg.MaxStoreEntries, time.Now)}
}

// UpdatingCards is, per document, the last message that shows its card saying the
// cloud copy is being updated («Обновляю…»). The docs handlers note it and the
// Notifier redraws it once the copy is up to date. Losing an entry is harmless:
// the card keeps saying so until it is opened again.
type UpdatingCards struct {
	m *tg.TTLMap[docsbot.DocumentID, originKey]
}

// NewUpdatingCards makes the shared memory; pass it to Register
// (WithUpdatingCards) and to NewNotifier (WithNotifierUpdatingCards). It lives as
// long as origins: a card redrawn later would lose its «К списку».
func NewUpdatingCards() *UpdatingCards {
	return &UpdatingCards{m: tg.NewTTLMap[docsbot.DocumentID, originKey](originTTL, tg.MaxStoreEntries, time.Now)}
}

// WithUpdatingCards makes the docs handlers note in c the cards that wait for a
// sync.
func WithUpdatingCards(c *UpdatingCards) Option {
	return func(d *docs) { d.updating = c.m }
}

// forgetCard drops what is noted of the message at: it shows something else now.
func forgetCard(m *tg.TTLMap[docsbot.DocumentID, originKey], at originKey) {
	m.DeleteFunc(func(_ docsbot.DocumentID, card originKey) bool { return card == at })
}

// noteCard is for a message about to show the document's card: it notes the card
// if the copy is being updated, and reports that. What was noted of the message
// before is forgotten either way.
func noteCard(m *tg.TTLMap[docsbot.DocumentID, originKey], at originKey, doc docsbot.Document) bool {
	forgetCard(m, at)
	if !doc.Syncing() {
		return false
	}
	m.Set(doc.ID, at)
	return true
}

// noteStatusCard is noteCard for a status message about to be redrawn: only that
// of a single document is its card.
func noteStatusCard(m *tg.TTLMap[docsbot.DocumentID, originKey], v docsbot.StatusView) (docsbot.DocumentID, bool) {
	at := originKey{v.Message.ChatID, v.Message.MessageID}
	if v.Message.Kind != docsbot.StatusSingle || len(v.Lines) != 1 {
		forgetCard(m, at)
		return "", false
	}
	return v.Lines[0].ID, noteCard(m, at, v.Lines[0])
}

// isNoted reports whether the message is still the one noted for the document.
func isNoted(m *tg.TTLMap[docsbot.DocumentID, originKey], id docsbot.DocumentID, at originKey) bool {
	shown, ok := m.Get(id)
	return ok && shown == at
}

// SettingsMessages is the settings-message memory shared by the docs handlers
// (which record the message) and NotifyConnected (which edits it).
type SettingsMessages struct {
	m *tg.TTLMap[int64, settingsMsg]
}

// NewSettingsMessages makes the shared memory; pass it to Register
// (WithSettingsMessages) and to NotifyConnected (WithConnectSettings).
func NewSettingsMessages() *SettingsMessages {
	return &SettingsMessages{m: tg.NewTTLMap[int64, settingsMsg](settingsTTL, tg.MaxStoreEntries, time.Now)}
}

// WithSettingsMessages makes the docs handlers record their /settings messages
// in m.
func WithSettingsMessages(m *SettingsMessages) Option {
	return func(d *docs) { d.settingsMsgs = m.m }
}

// origin is where the card message was opened from; "" when unknown or expired.
func (d *docs) origin(chat int64, msg int) string {
	orig, _ := d.origins.Get(originKey{chat, msg})
	return orig
}
