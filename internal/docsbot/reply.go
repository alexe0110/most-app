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
// document had a file in a cloud that could not be trashed (not the active one),
// so the user has to remove it by hand; Provider is that cloud.
type Deleted struct {
	RemoteKept bool
	Provider   Provider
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
}

// Catalog lists categories with their saved-document counts. NotInDrive and
// Storage drive the 📥 banner, shown only once cloud storage is connected.
type Catalog struct {
	Counts     []CategoryCount
	NotInDrive int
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
}

// SettingsView is the /settings screen: storage state and document counts.
type SettingsView struct {
	// Storage is the user's active cloud, "" when none is connected.
	Storage Provider
	// Chosen is the user's chosen cloud, connected or not: set without Storage
	// when access to it was lost and the user has to connect it again.
	Chosen Provider
	Total  int
	// InDrive is saved documents backed up to the active cloud; 0 without one.
	InDrive int
	// OtherClouds is saved documents backed up to clouds other than the active
	// one, by provider, without empty entries; nil without an active cloud.
	OtherClouds []CloudCount
	// OnlyTelegram is saved documents neither backed up (to any cloud) nor failed.
	OnlyTelegram int
	Failed       int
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
	// Chosen is the user's chosen cloud, connected or not ("" for none): where
	// the uploads go and FolderByCat's folders are.
	Chosen Provider
}
