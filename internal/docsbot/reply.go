package docsbot

import "time"

// Reply is the meaning of a use case's answer; the channel adapter renders it
// into messages and buttons. Only the branching use cases return this interface;
// single-outcome ones return their concrete type.
type Reply interface{ isReply() }

// NeedCategory asks the user to choose a category for a freshly received file.
type NeedCategory struct{ Doc Document }

// AlreadySaved means the same file was saved before (deduplicated).
type AlreadySaved struct{ Doc Document }

// Saved means the document is stored. OfferDrive nudges the user to connect
// cloud storage (on the 1st and 5th document, while it is not connected).
type Saved struct {
	Doc        Document
	OfferDrive bool
	// Already is true when the document was saved before this call (double tap,
	// parallel tap): nothing new happened and callers must not track or redraw it.
	Already bool
	// First is true when this is the user's only saved document: the channel tells
	// how to find it. Deleting everything and saving again repeats it.
	First bool
}

// Replaced means the document's file was swapped for a new one (id, title and
// category are unchanged). Doc is the document as it is now.
type Replaced struct{ Doc Document }

// ReplaceBusy means the document cannot be replaced right now: it is still
// uploading or a cloud sync is in flight.
type ReplaceBusy struct{}

// ReplaceMissing means the document's remote file is gone; the user must re-upload
// it before replacing. Provider is the cloud the file was in.
type ReplaceMissing struct{ Provider Provider }

// TooManyPending means the user already has too many files awaiting a category;
// the new file was not stored.
type TooManyPending struct{}

// RateLimited means the user sent too many files within a minute; the file was not stored.
type RateLimited struct{}

// QuotaExceeded means the user reached the document limit; the file was not stored.
type QuotaExceeded struct{}

func (NeedCategory) isReply()   {}
func (AlreadySaved) isReply()   {}
func (Saved) isReply()          {}
func (Replaced) isReply()       {}
func (ReplaceBusy) isReply()    {}
func (ReplaceMissing) isReply() {}
func (TooManyPending) isReply() {}
func (RateLimited) isReply()    {}
func (QuotaExceeded) isReply()  {}

// SavedGroup is the outcome of saving a whole album: every document with its
// own Saved result. OfferDrive is true if any of them asked for the Drive nudge.
// Docs holds only the documents this call saved; Already is true when there were
// none (the album was saved by an earlier or parallel tap). First is true if any
// of them was the user's first document.
type SavedGroup struct {
	Docs       []Document
	OfferDrive bool
	Already    bool
	First      bool
}

// Deleted is the outcome of deleting a document. RemoteKept is true when the
// document had a file in a cloud that could not be trashed (not the active one,
// or another account of it: OtherAccount), so the user has to remove it by
// hand; Provider is that cloud.
type Deleted struct {
	Unconfirmed  bool // an unresolved cloud write may still be in flight
	RemoteKept   bool
	Provider     Provider
	OtherAccount bool
}

// Card is one document's detail view.
type Card struct {
	Doc Document
	// CategoryFolderID is the id of the document's category folder in the cloud;
	// empty while the folder has not been created.
	CategoryFolderID string
	// FileInOldFolder is set right after a backed-up document changed category
	// while its cloud is not the active one: the file stays in its previous
	// category folder, so the card links to the file.
	FileInOldFolder bool
	// Chosen is the user's chosen cloud, connected or not ("" for none): where
	// CategoryFolderID is and where an upload of the document goes.
	Chosen Provider
	// OtherAccount means the copy is in the chosen cloud, but in another account
	// than the connection's: the bot leaves it as it is.
	OtherAccount bool
	// Unverified means ownership of the copy could not be confirmed.
	Unverified bool
	// Reminder is the document's expiry reminder, nil when it has none.
	Reminder *Reminder
}

// Catalog lists categories with their saved-document counts. NotInDrive and
// Storage drive the 📥 banner, shown only once cloud storage is connected.
type Catalog struct {
	// Counts holds the regular categories (AllCategories) that have documents.
	Counts []CategoryCount
	// Inbox counts the saved documents in CatInbox, shown apart from Counts.
	Inbox      int
	NotInDrive int
	// Expiries counts the user's reminders whose expiry is today or later.
	Expiries int
	// Storage is the user's active cloud, "" when none is connected.
	Storage Provider
}

// CategoryPage is one page of a category's documents.
type CategoryPage struct {
	Category Category
	Docs     []Document
	Page     int // 1-based
	Pages    int
	Total    int
	// Storage is the user's active cloud, "" when none is connected.
	Storage  Provider
	FolderID string // the category's folder in the chosen cloud; empty if not created yet
	// Chosen is the user's chosen cloud, connected or not ("" for none): where FolderID is.
	Chosen Provider
	// Account is the chosen cloud's account ("" unknown): a copy there in
	// another account is marked as elsewhere.
	Account AccountKey
}

// Found holds search results for a query. BlankQuery is set when the query was
// empty after trimming: nothing was searched and the channel shows a hint.
// Storage is the user's active cloud ("" when none is connected): the channel
// marks each document's place (this cloud, another one, Telegram only) against it.
type Found struct {
	Query      string
	Docs       []Document
	BlankQuery bool
	Storage    Provider
	// Account is the active cloud's account, like CategoryPage.Account.
	Account AccountKey
	// Page is the 1-based page of matches Docs are, searchLimit per page; More
	// reports matches after it. The total is not counted: only that more exist.
	Page int
	More bool
}

// From is the position of the page's first match among all matches, 1-based;
// a zero Page counts as the first.
func (f Found) From() int { return (max(f.Page, 1)-1)*searchLimit + 1 }

// SettingsView is the /settings screen: storage state and document counts.
type SettingsView struct {
	// Storage is the user's active cloud, "" when none is connected.
	Storage Provider
	// Chosen is the user's chosen cloud, connected or not: set without Storage
	// when access to it was lost and the user has to connect it again.
	Chosen Provider
	Total  int
	// InDrive is saved documents with a copy recorded in the active cloud, in
	// its account or one not known yet; 0 without one. A recorded copy, not a
	// live check: the file may have gone since.
	InDrive int
	// OtherClouds is saved documents backed up to clouds other than the active
	// one, by provider, without empty entries; nil without an active cloud.
	OtherClouds []CloudCount
	// OtherAccount is saved documents backed up to the active cloud, but in
	// another account than the connection's; 0 without an active cloud.
	OtherAccount int
	// AccountUnknown means the chosen grant works but its account is unknown,
	// and failed uploads wait on it: their retry needs the account.
	AccountUnknown bool
	// OnlyTelegram counts saved documents without a recorded or ambiguous cloud copy.
	OnlyTelegram int
	Failed       int
	Retryable    int
	Unknown      int
	// InlineEnabled is the «send from any chat» switch.
	InlineEnabled bool
}

// CloudCount is the number of documents backed up to one cloud.
type CloudCount struct {
	Provider Provider
	Count    int
}

// ExportCursor is where an export page ends: the (CreatedAt, ID) of its last
// document. The zero cursor starts from the oldest document.
type ExportCursor struct {
	CreatedAt time.Time
	ID        DocumentID
}

// IsZero reports the cursor that starts from the beginning.
func (c ExportCursor) IsZero() bool { return c.ID == "" }

// Export is one page of documents to resend from Telegram. Next is the cursor
// to continue from; Remaining counts the saved documents after this page.
type Export struct {
	Docs      []Document
	Next      ExportCursor
	Remaining int
}

// NextPage is how many documents the next page of the export will send.
func (e Export) NextPage() int { return min(e.Remaining, exportLimit) }

// CopyCheckStop is why a page of the explicit copy check ended.
type CopyCheckStop int

// Copy check stops.
const (
	// CopyCheckDone: every copy of the page was looked at.
	CopyCheckDone CopyCheckStop = iota
	// CopyCheckNotConnected: no active cloud, nothing was checked.
	CopyCheckNotConnected
	// CopyCheckInterrupted: stopped by the user or out of time; continuing
	// from Next starts with the copy that was not checked.
	CopyCheckInterrupted
	// CopyCheckUnavailable: the cloud did not answer (network, timeout,
	// throttling); the rest of the page is left for later.
	CopyCheckUnavailable
	// CopyCheckRevoked: access to the cloud is lost; the user must reconnect.
	CopyCheckRevoked
	// CopyCheckChanged: the connection changed during the check; its results
	// speak for the old one, so the check starts over.
	CopyCheckChanged
)

// CopyCursor continues a check only within the original connection.
type CopyCursor struct {
	ExportCursor
	Target CloudTarget
}

// CopyCheck is one page of the explicit check of recorded copies in the active
// cloud. Each checked copy is counted once. Nothing of it is stored: the only
// lasting effect is the sync status a card check sets (ok <-> missing, manual).
type CopyCheck struct {
	Provider Provider // the active cloud
	Stop     CopyCheckStop
	// Present: the cloud confirmed the file. Missing: the cloud said it is
	// not there; MissingDocs are those documents, to open their cards.
	Present, Missing int
	MissingDocs      []Document
	// Unknown: the cloud gave no definite answer, which is not a missing file.
	Unknown int
	// OtherAccount: the copy turned out to be another account's.
	OtherAccount int
	// Skipped: copies the bot does not check (a Yandex Disk copy of an unknown
	// account, one waiting for manual recovery or a write of unclear outcome).
	Skipped int
	// Recent: copies, among Present, Missing and OtherAccount, looked up less
	// than a minute ago and reported by that lookup's answer.
	Recent int
	// Next continues the check after the last copy looked at; Total is every
	// copy the check goes through, Remaining those after Next.
	Next             CopyCursor
	Total, Remaining int
	// CheckedAt is when the check ran, in the service's time zone.
	CheckedAt time.Time
}

// Checked is how many copies the page looked at.
func (c CopyCheck) Checked() int {
	return c.Present + c.Missing + c.Unknown + c.OtherAccount + c.Skipped
}

// NextPage is how many copies the next page will check.
func (c CopyCheck) NextPage() int { return min(c.Remaining, copyCheckPage) }

// StatusView is what the channel needs to render/refresh a batch status message.
// Grouped is false when the document is not part of a status message (then the
// adapter falls back to a single per-document message).
type StatusView struct {
	Doc         Document
	Grouped     bool
	Message     StatusMessage
	Lines       []Document
	FolderByCat map[Category]string
	AllTerminal bool
	Reminder    *Reminder // only for a single-document card
	// Chosen is the user's chosen cloud, connected or not ("" for none): where
	// the uploads go and FolderByCat's folders are.
	Chosen Provider
	// Account is the verified account of the selected cloud.
	Account AccountKey
}

// Card returns a status document with its account-aware card fields.
func (v StatusView) Card(doc Document) Card {
	b := Binding{Provider: v.Chosen, Account: v.Account}
	class := b.Copy(doc)
	card := Card{Doc: doc, Reminder: v.Reminder, Chosen: v.Chosen, OtherAccount: class == CopyOtherAccount, Unverified: class == CopyUnverified}
	if !doc.BackupReason.Manual() && (class == CopyOwn || class == CopyNone) {
		card.CategoryFolderID = v.FolderByCat[doc.Category]
	}
	return card
}
