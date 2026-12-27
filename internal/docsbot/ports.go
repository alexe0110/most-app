package docsbot

import (
	"context"
	"time"
)

// Repo stores documents. Every method is scoped by user id, so one user can
// never reach another's documents. Declared here, at the consumer; implemented
// by docsbot/postgres.
type Repo interface {
	LockCloudWork(ctx context.Context, user UserID, id DocumentID) (context.Context, func(), error)
	// Admit stores a received file as pending (no category yet) if it fits
	// limits, in one transaction under the owner's row lock, so parallel sends
	// of one user are decided one at a time. A file the user already has is
	// AdmissionDuplicate with that document, whatever the limits; otherwise
	// limits.Verdict decides. If that document is still pending, its wait for a
	// category starts over (CreatedAt), and a file of an album moves it to that
	// album, along with whatever was pending in the album it had before.
	// ErrNotFound if the user has no active row.
	Admit(ctx context.Context, in IncomingFile, limits IntakeLimits) (Admission, error)
	// DocumentByFileUniqueID returns the user's document for this Telegram
	// file, or ErrNotFound.
	DocumentByFileUniqueID(ctx context.Context, user UserID, uniqueID string) (Document, error)
	// DocumentByID returns the user's document, or ErrNotFound.
	DocumentByID(ctx context.Context, user UserID, id DocumentID) (Document, error)
	// PendingByMediaGroup lists the user's still-pending documents of one album, oldest first.
	PendingByMediaGroup(ctx context.Context, user UserID, group string) ([]Document, error)
	// DeletePendingAlbumDocuments removes only the specified pending originals
	// in the user's album and returns the number removed.
	DeletePendingAlbumDocuments(ctx context.Context, user UserID, group string, offered []DocumentID) (int, error)
	// NumberPendingAlbum retitles those of the ordered documents that are still
	// pending in the user's album to "base (1)", "base (2)", ... and their
	// extension, in one statement.
	NumberPendingAlbum(ctx context.Context, user UserID, group, base string, ordered []AlbumPart) error
	// PurgeStalePending deletes every user's pending documents created before
	// olderThan and returns how many were removed.
	PurgeStalePending(ctx context.Context, olderThan time.Time) (int, error)
	SetBackupStatus(ctx context.Context, user UserID, id DocumentID, s BackupStatus) error
	// FailBackup marks the upload failed and stores the reason (BackupReason*).
	// Any other status change clears the reason.
	FailBackup(ctx context.Context, user UserID, id DocumentID, reason BackupReason) error
	// MarkUploading sets backup_status=uploading WITHOUT touching updated_at, so
	// the stuck-clock keeps running from enqueue time (sweeper 24h backstop).
	MarkUploading(ctx context.Context, user UserID, id DocumentID, from BackupStatus) error
	// ReserveIndependent marks an attempt ambiguous before sending any bytes.
	ReserveIndependent(ctx context.Context, user UserID, id DocumentID, attempt IndependentReservation) (bool, error)
	// FinishIndependent records the definitive result only for that reservation.
	FinishIndependent(ctx context.Context, user UserID, id DocumentID, result IndependentResult) error
	// ReleaseIndependent queues the upload again and forgets that reservation:
	// nothing was stored at its locator.
	ReleaseIndependent(ctx context.Context, user UserID, id DocumentID, locator string) error
	// CountSaved counts the user's saved documents.
	CountSaved(ctx context.Context, user UserID) (int, error)
	CategoryCounts(ctx context.Context, user UserID) ([]CategoryCount, error)
	ListByCategory(ctx context.Context, user UserID, cat Category, limit, offset int) ([]Document, error)
	// Search lists one page of the user's saved documents matching q, best
	// match first; SearchQuery defines matching and order.
	Search(ctx context.Context, user UserID, q SearchQuery) ([]Document, error)
	// RecentSaved lists up to limit of the user's newest saved documents (inline mode).
	RecentSaved(ctx context.Context, user UserID, limit int) ([]Document, error)
	// InlineEnabled reports whether the user allows inline mode; false until
	// they turn it on.
	InlineEnabled(ctx context.Context, user UserID) (bool, error)
	// SetInlineEnabled stores the user's inline-mode switch.
	SetInlineEnabled(ctx context.Context, user UserID, on bool) error
	// CloudBinding returns the user's chosen cloud (docs_settings.storage_provider)
	// with its connection: whether it is active, its account and generation. The
	// zero Binding when none is chosen. A revoked grant keeps the choice; a
	// disconnect clears it.
	CloudBinding(ctx context.Context, user UserID) (Binding, error)
	// BindCopy records the account that holds the document's unverified copy.
	// It reports false, changing nothing, when the copy changed or is bound
	// already, or the connection's generation moved on.
	BindCopy(ctx context.Context, user UserID, id DocumentID, b CopyBinding) (bool, error)
	// TransitionSyncStatus moves a backed-up document from one sync_status to
	// another, clearing sync_reason, only while it still has the from status. It
	// reports false when the status moved on (e.g. an edit queued a sync), the
	// row now points at another remote file than remoteID, the document is gone,
	// or the connection the check ran under got a new consent, so a stale check
	// never overwrites newer state.
	TransitionSyncStatus(ctx context.Context, user UserID, id DocumentID, change SyncTransition) (bool, error)
	// BackupStatusCounts returns the user's saved-document counts grouped by the
	// state of the upload and of the copy (BackupStatusCount).
	BackupStatusCounts(ctx context.Context, user UserID) ([]BackupStatusCount, error)
	// SavedForExport lists up to limit of the user's saved documents after the
	// cursor, ordered by (CreatedAt, ID), to resend from Telegram.
	SavedForExport(ctx context.Context, user UserID, after ExportCursor, limit int) ([]Document, error)
	// CountSavedAfter counts the user's saved documents after the cursor.
	CountSavedAfter(ctx context.Context, user UserID, after ExportCursor) (int, error)
	// CopiesToCheck lists up to q.Limit of the user's saved documents backed up to
	// q.Provider, not known to be in another account than q.Account, after q.After,
	// ordered by (CreatedAt, ID). Separate copies on Yandex Disk are not among them.
	CopiesToCheck(ctx context.Context, user UserID, q CopyQuery) ([]Document, error)
	// CountCopiesToCheck counts the documents CopiesToCheck goes through: all
	// of them, and those after q.After.
	CountCopiesToCheck(ctx context.Context, user UserID, q CopyQuery) (total, after int, err error)
	// StuckUploads lists saved documents stuck in pending/uploading since before
	// olderThan, for users with an active storage integration, oldest first.
	StuckUploads(ctx context.Context, olderThan time.Time, limit int) ([]StuckUpload, error)
	// StuckSyncs lists backed-up documents whose sync has been pending since before
	// olderThan, for users with an active storage integration, oldest first.
	StuckSyncs(ctx context.Context, olderThan time.Time, limit int) ([]StuckUpload, error)
	// DeleteUserData deletes the user's queued jobs, documents with their reminders,
	// drive_folders, integrations, events and feedback links, clears users.source and users.first_start_at and
	// soft-deletes the user (users.deleted_at), all in one transaction.
	DeleteUserData(ctx context.Context, user UserID) error
}

// StuckUpload is a saved document stuck mid-upload (pending/uploading) for a
// user whose cloud storage is connected.
type StuckUpload struct {
	// Binding identifies the connection when the stale work was found.
	Binding   *Binding
	User      UserID
	ID        DocumentID
	UpdatedAt time.Time
}

// CategoryCount is the number of saved documents in a category.
type CategoryCount struct {
	Category Category
	Count    int
}

// CopyQuery selects the recorded copies the explicit copy check goes through:
// in Provider, held by Account or an account not known ("" unknown matches
// every copy), after the keyset cursor After, at most Limit of them.
type CopyQuery struct {
	Provider Provider
	Account  AccountKey
	After    ExportCursor
	Limit    int
}

// AlbumPart is a document of an album that gets a numbered title.
type AlbumPart struct {
	ID  DocumentID
	Ext string // ends the title; "" for none
}

// BackupStatusCount is the number of saved documents that share the state of
// the upload and of the copy; Provider is "" for documents never placed in a
// cloud, Account "" for copies not verified.
type BackupStatusCount struct {
	Status     BackupStatus
	Reason     BackupReason
	Provider   Provider
	Account    AccountKey
	Sync       SyncStatus
	SyncReason string
	Count      int
}

// document is any of the counted documents, as far as its copy goes.
func (c BackupStatusCount) document() Document {
	return Document{
		BackupStatus: c.Status, BackupReason: c.Reason, BackupProvider: c.Provider, BackupAccount: c.Account,
		SyncStatus: c.Sync, SyncReason: c.SyncReason,
	}
}

// Storage stores files in one cloud. Whether the user's connection to it works
// is part of Repo.CloudBinding.
type Storage interface {
	// Upload stores the document's bytes on the user's cloud storage. A revoked grant
	// returns ErrStorageRevoked. ErrUploadUnclear means the file may be there, any
	// other error that nothing was stored. A repeat finds the file by DocID and
	// makes no second one, provided the cloud lists it by then (FindOnly).
	Upload(ctx context.Context, user UserID, in StorageUpload) (RemoteFile, error)
	// Revoke best-effort revokes the user's storage access at the provider and marks the
	// integration revoked locally. The adapter guarantees the local revoke even if
	// the provider is unreachable; an error means the local state could not be updated.
	Revoke(ctx context.Context, user UserID) error
	// Disconnect is a user-initiated disconnect: it marks the integration
	// disconnected-by-user, cancels queued uploads and resets pending documents atomically.
	Disconnect(ctx context.Context, user UserID) error
	// Place puts the remote file into the category's folder under the name and
	// returns its current remote id. Unsupported changes return ErrStorageManual.
	Place(ctx context.Context, user UserID, p Placement) (string, error)
	// Trash moves the remote file to the provider's trash, never deleting it for good.
	Trash(ctx context.Context, user UserID, file RemoteRef) error
	// FileExists confirms the expected remote file. Uncertain identity returns
	// ErrStorageManual, whereas a missing locator returns false.
	FileExists(ctx context.Context, user UserID, file Placement) (bool, error)
	// Replace applies or verifies the desired bytes. An adapter that verifies
	// placement in the same operation returns the verified locator.
	Replace(ctx context.Context, user UserID, r Replacement) (ReplacementResult, error)
	// Owner returns the account key of the remote file's owner, as the current
	// connection sees it. A missing file is ErrRemoteMissing, one in the trash
	// ErrRemoteTrashed; a cloud that cannot tell returns ErrStorageManual.
	Owner(ctx context.Context, user UserID, file RemoteRef) (AccountKey, error)
}

// RemoteRef identifies the document and the locator of its remote copy, and the
// account that holds it ("" unverified).
type RemoteRef struct {
	DocID    DocumentID
	RemoteID string
	Account  AccountKey
}

// SyncTransition guards a remote check against a concurrent change or
// replacement, and against a new consent: Generation is the connection's to the
// copy's cloud when the check started.
type SyncTransition struct {
	RemoteID    string
	MetaVersion int
	From, To    SyncStatus
	Reason      string
	Generation  int64
	FromReason  string
}

// Placement is where Storage.Place puts a remote file. Yandex Disk requires
// the expected DocID for verification. Google Drive uses its own object ID.
// Account is the connection's account, which scopes the folder cache ("" skips it).
type Placement struct {
	DocID    string
	RemoteID string
	Category Category
	Name     string
	Account  AccountKey
}

// Replacement is new content for an existing remote file. DocID is the
// document's id, used like Placement.DocID.
type Replacement struct {
	DocID    string
	RemoteID string
	MIME     string
	Data     []byte
	Category Category
	Name     string
}

// ReplacementResult describes the placement already verified with the desired
// bytes. If Placed is false, the caller still needs to call Place.
type ReplacementResult struct {
	RemoteID string
	Placed   bool
}

// StorageUpload is a file to copy to the user's cloud storage.
type StorageUpload struct {
	Category Category
	Name     string
	MIME     string
	Data     []byte
	DocID    string // stable document id the adapter stores with the remote file for idempotent re-upload
	// Account is the connection's account, which scopes the folder cache ("" skips it).
	Account AccountKey
	// FindOnly takes only a file that an earlier upload has left: nothing is sent,
	// and without one the answer is ErrUploadSettling.
	FindOnly bool
}

// RemoteFile is a stored remote file.
type RemoteFile struct {
	ID             string
	NeedsPlacement bool
}

// PreparedUpload contains a verified legacy file or a signed link ready for PUT.
type PreparedUpload struct {
	File RemoteFile
	Href string
}

// IndependentStorage makes a copy that never overwrites a file, at a path that
// is durably reserved before the file is sent.
type IndependentStorage interface {
	// PrepareUpload sends no file. ErrStorageManual means a previous copy may exist.
	PrepareUpload(context.Context, UserID, StorageUpload) (PreparedUpload, error)
	// PutIndependent sends the file. ErrIndependentCopy means it is stored,
	// ErrUploadRefused and ErrStorageFull that it is not; after any other error
	// that is not known.
	PutIndependent(context.Context, UserID, PreparedUpload, StorageUpload) error
	// ResumeIndependent looks for the file at the reserved locator after an
	// unknown result and sends it there again if there is none.
	// ErrIndependentCopy means it is stored, ErrStorageManual that another file is
	// in its place; after any other error the result is still not known.
	ResumeIndependent(ctx context.Context, user UserID, locator string, in StorageUpload) error
}

// IndependentReservation identifies the document snapshot used for preparation.
type IndependentReservation struct {
	Locator string
	Version int
}

// IndependentResult is the outcome of the exact reserved upload.
type IndependentResult struct {
	Locator string
	Version int
	Reason  BackupReason
	Pages   int
}

// PageCounter counts the pages of a PDF; declared by the domain, implemented in
// wiring over platform/convert (the domain does not import it).
type PageCounter interface {
	PageCount(ctx context.Context, data []byte) (int, error)
}

// FileSource downloads a stored Telegram file by its file_id. A file above the
// Bot API limit returns ErrFileTooLarge.
type FileSource interface {
	Download(ctx context.Context, fileID string) (data []byte, mime string, err error)
}

// Folders reports the cached folder id of a user's category in one cloud
// account, if known; an unknown account ("") knows none.
type Folders interface {
	CategoryFolderID(ctx context.Context, user UserID, provider Provider, account AccountKey, cat Category) (id string, ok bool, err error)
}

// Uploads writes a document's upload state together with its cloud upload job.
type Uploads interface {
	// SaveChosen sets the category of a pending document, marks it saved and, in
	// the same transaction, applies the backup outcome of the choice (queuing the
	// upload job for BackupPending). It takes the owner's row lock first, like
	// Repo.Admit. With c.TitleBase, a document whose stored title is still blank
	// gets the first automatic title its saved documents in the category do not
	// use (PickAutoTitle); a title written meanwhile (album numbering, a rename)
	// is kept. title is the document's title after the save. saved is false,
	// changing nothing, when the document was not pending (already saved, or gone).
	SaveChosen(ctx context.Context, c SaveChoice) (title string, saved bool, err error)
	// RequeueUpload inserts the upload job only, unique, without touching
	// backup_status or updated_at; a live job dedups to a no-op.
	RequeueUpload(ctx context.Context, user UserID, id DocumentID) error
	// RetryUpload moves a failed document to pending and queues its upload in the
	// same transaction; a backed-up document whose remote file is missing is
	// taken too and loses its file id. One of unknown outcome goes to uploading,
	// and only while the connection ctx expects is to Google Drive
	// (Document.UploadRetryable). queued is false, changing nothing, for any
	// other state or a foreign document. With card set, the same transaction also
	// opens a single status message there and moves the document to it, so that
	// the outcome redraws the card; a document of a status message where another
	// upload is still running (UploadsRunning) stays in it.
	RetryUpload(ctx context.Context, user UserID, id DocumentID, card CardMessage) (queued bool, err error)
	// StartGroupedUpload, in one transaction, takes the documents g.Claim picks as
	// RetryUpload does, opens a transfer status message on g's Telegram message,
	// attaches them to it and queues their uploads. ok is false, changing nothing,
	// when no document qualifies. Concurrent callers never take the same document.
	StartGroupedUpload(ctx context.Context, g GroupedUpload) (id StatusMessageID, ok bool, err error)
}

// CardMessage is the Telegram message a document's card is on; zero for none.
type CardMessage struct {
	ChatID    int64
	MessageID int
}

// GroupedUpload is a bulk upload tracked by one transfer status message that
// takes over an existing Telegram message.
type GroupedUpload struct {
	User      UserID
	ChatID    int64
	MessageID int
	Claim     GroupedClaim
}

// GroupedClaim picks the documents a GroupedUpload takes.
type GroupedClaim string

// Grouped claims.
const (
	ClaimNotBackedUp   GroupedClaim = "not_backed_up" // saved documents not in the cloud: none or failed
	ClaimFailedUploads GroupedClaim = "failed"        // failed uploads only
)

// SaveChoice is the user's category choice for a pending document, with
// everything that is written along with it.
type SaveChoice struct {
	User     UserID
	ID       DocumentID
	Category Category
	// TitleBase, when set, gives the document an automatic title made from it at
	// save time ("<category label> — dd.mm.yyyy", then " (2)"...); empty keeps
	// the stored title.
	TitleBase string
	// Backup is BackupNone (storage not connected), BackupPending (queue the upload)
	// or BackupTooLarge (connected, but the file exceeds MaxDriveBytes).
	Backup BackupStatus
}

// Syncs applies changes that the cloud copy must follow. Every method commits
// the database change together with its job in one transaction; whether a job is
// needed is decided in SQL under the row lock. Methods taking cloud (the user's
// binding) act on the cloud copy too, but only on a copy the binding acts on
// (Binding.Acts); for any other document only the row changes.
type Syncs interface {
	ClaimRemoteSync(ctx context.Context, user UserID, doc Document) (bool, error)
	CompleteRemoteSync(ctx context.Context, user UserID, doc Document, outcome RemoteSyncOutcome) (Document, error)
	// SetTitle renames the document; a document backed up to cloud with a live
	// file also queues a sync. ErrNotFound if the user has no such document.
	SetTitle(ctx context.Context, user UserID, id DocumentID, title string, cloud Binding) (queued bool, err error)
	// SetCategory recategorizes the document, queuing a sync like SetTitle.
	SetCategory(ctx context.Context, user UserID, id DocumentID, cat Category, cloud Binding) (queued bool, err error)
	// RetrySync moves a failed sync back to pending and queues it; false when it was not failed.
	RetrySync(ctx context.Context, user UserID, id DocumentID) (bool, error)
	// MarkBackedUp records a successful upload (backup_status=backed_up, the cloud
	// and the remote file id) and, in the same transaction, marks the document
	// sync-pending and queues a sync when its meta_version differs from
	// up.StartVersion (title or category changed during the upload). up.Pages > 0
	// records the PDF's page count. The copy's account is the connection's at
	// up.Generation. ErrNotFound if the document was deleted meanwhile,
	// ErrBindingChanged if the connection got a new consent.
	MarkBackedUp(ctx context.Context, user UserID, id DocumentID, up BackedUp) (queued bool, err error)
	// ReplaceContent swaps the document's file for in (file ids, size, MIME) and
	// bumps meta_version; a document backed up to cloud also goes content_dirty
	// and sync-pending with a sync queued, all in one transaction; any other
	// document changes in the row only. It reports false,
	// changing nothing, when the document is gone, uploading, or has a sync in
	// flight or a missing remote file. ErrDuplicateFile if the user already has
	// another document with this file.
	ReplaceContent(ctx context.Context, user UserID, id DocumentID, in IncomingFile, cloud Binding) (replaced bool, err error)
	// DeleteDocument deletes the document row. When the deleted row had a live
	// remote file the binding acts on, trashing it is queued in the same
	// transaction; a live file in no cloud, another one or another account stays,
	// and the result reports that with the file's cloud, read from the deleted
	// row. A document whose file is missing in the cloud counts as having none.
	// ErrNotFound if the user has no such document.
	DeleteDocument(ctx context.Context, user UserID, id DocumentID, cloud Binding) (Deleted, error)
	// RequeueSync inserts the sync job only, unique, without touching the
	// document, so a live job dedups to a no-op and the stuck clock keeps running.
	RequeueSync(ctx context.Context, user UserID, id DocumentID) error
}

// StatusMessages persists the per-batch upload status message and the documents
// attached to it. Declared by the domain, implemented by docsbot/postgres.
type StatusMessages interface {
	// OpenForUser returns the user's newest unclosed status message, if any.
	OpenForUser(ctx context.Context, user UserID) (StatusMessage, bool, error)
	Create(ctx context.Context, user UserID, chatID int64, messageID int, kind StatusKind) (StatusMessage, error)
	Close(ctx context.Context, user UserID, id StatusMessageID) error
	SetMessageID(ctx context.Context, user UserID, id StatusMessageID, messageID int) error
	Attach(ctx context.Context, user UserID, doc DocumentID, id StatusMessageID) error
	DocumentsIn(ctx context.Context, user UserID, id StatusMessageID) ([]Document, error)
	// ByID returns the user's status message, or ErrNotFound (also for another user's).
	ByID(ctx context.Context, user UserID, id StatusMessageID) (StatusMessage, error)
	// PurgeClosed deletes every user's status messages closed before olderThan
	// and returns how many were removed; the documents they listed stay. A message
	// with a retryable failed upload is kept: its retry button still needs it.
	PurgeClosed(ctx context.Context, olderThan time.Time) (int, error)
}

// Events stores product events (docs/metrics.sql reads them). Declared here, at the
// consumer; implemented by docsbot/postgres. A failure is never fatal to the
// caller, see Service.Track.
type Events interface {
	// Record stores one event; an empty Event.User stores it anonymously.
	Record(ctx context.Context, e Event) error
	// RecordStart stores a start event, with source and first as its props, in one
	// transaction with the attribution: first is true when users.first_start_at is
	// still empty, and it is set then. That mark is durable: neither the rollout of
	// event tracking (existing users are backfilled) nor the expiry of old events
	// makes a user new. Only on a first start is source (if not empty) written to
	// users.source, and never over a stored one; a first start also records inline
	// mode off when the user has no setting yet (rollback safety, see migration
	// 0020), never over a stored one.
	RecordStart(ctx context.Context, user UserID, source string) (first bool, err error)
}

// Feedback keeps the link between a message in the feedback chat and the user who
// wrote it, so the team's reply finds its way back. Declared here, at the
// consumer; implemented by docsbot/postgres.
type Feedback interface {
	// RecordFeedback stores the messages of one request (the header and the copies)
	// in one write, so a half-saved request cannot leave a reply without an addressee.
	RecordFeedback(ctx context.Context, r FeedbackRecord) error
	// CountFeedbackSince counts the user's requests (not messages) made since the given time.
	CountFeedbackSince(ctx context.Context, user UserID, since time.Time) (int, error)
	// FeedbackAuthor returns the Telegram id of the user behind a message of the
	// feedback chat, or ErrFeedbackNotFound if it is unknown or the user is deleted.
	FeedbackAuthor(ctx context.Context, chatID int64, msgID int) (tgUserID int64, err error)
}

// Reminders stores the documents' expiry reminders, one per document, and
// schedules their notification jobs. Every method is scoped by user. Declared
// here, at the consumer; implemented by docsbot/postgres.
type Reminders interface {
	// SetReminder creates or replaces the document's reminder with a new version
	// and, in the same transaction, schedules its job at p.RemindAt. ErrNotFound
	// if the user has no such document.
	SetReminder(ctx context.Context, user UserID, p ReminderPlan) (Reminder, error)
	// Reminder returns the document's reminder; false when it has none.
	Reminder(ctx context.Context, user UserID, id DocumentID) (Reminder, bool, error)
	// DeleteReminder removes the document's reminder, if any. Its queued job
	// stays and does nothing.
	DeleteReminder(ctx context.Context, user UserID, id DocumentID) error
	// UpcomingReminders lists up to limit of the user's reminders expiring on
	// or after from, soonest first, then by document id, with the titles.
	UpcomingReminders(ctx context.Context, user UserID, from Date, limit int) ([]UpcomingReminder, error)
	// CountUpcomingReminders counts the reminders UpcomingReminders goes through.
	CountUpcomingReminders(ctx context.Context, user UserID, from Date) (int, error)
	// DueReminder returns the reminder a job of that version was scheduled for,
	// or ErrNotFound when it no longer stands: changed, deleted, already closed,
	// or its document or owner is gone.
	DueReminder(ctx context.Context, user UserID, id DocumentID, version int64) (Reminder, error)
	// MarkReminderSent closes the reminder of that version at the given time; false
	// when it changed or was closed meanwhile.
	MarkReminderSent(ctx context.Context, user UserID, id DocumentID, version int64, at time.Time) (bool, error)
}

// RemoteSyncOutcome records an observed outcome of the claimed remote write.
type RemoteSyncOutcome struct {
	RemoteID string
	Status   SyncStatus
	Reason   string
}
