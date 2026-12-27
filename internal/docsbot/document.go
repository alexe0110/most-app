package docsbot

import "time"

// UserID is a user's internal (UUID) identifier.
type UserID string

// DocumentID is a document's internal (UUID) identifier.
type DocumentID string

// StatusMessageID is a batch status message's internal (UUID) identifier.
type StatusMessageID string

// Status is the document's own lifecycle, independent of cloud storage.
type Status string

// A document is pending until its category is chosen, then saved.
const (
	StatusPending Status = "pending"
	StatusSaved   Status = "saved"
)

// BackupStatus tracks the cloud upload, separate from Status. It stays none
// until cloud storage is connected.
type BackupStatus string

// Cloud upload lifecycle (model.md).
const (
	BackupNone      BackupStatus = "none"
	BackupPending   BackupStatus = "pending"
	BackupUploading BackupStatus = "uploading" // a file may have been sent to Google Drive
	BackupBackedUp  BackupStatus = "backed_up"
	BackupFailed    BackupStatus = "failed"
	// BackupTooLarge marks a file above the Telegram download limit; it stays in Telegram.
	BackupTooLarge BackupStatus = "too_large"
)

// Terminal reports whether the upload has reached a final state: backed up,
// failed, too large or left in Telegram.
func (b BackupStatus) Terminal() bool {
	return b == BackupBackedUp || b == BackupFailed || b == BackupTooLarge || b == BackupNone
}

// Provider names a cloud storage service: the one a document was backed up to,
// and the one the user chose.
type Provider string

// ProviderGoogle is Google Drive. The same value is the provider constant of
// platform/oauth and a value of the check constraints in migrations 0015 and
// 0018: a copy forced by layering (the domain imports neither).
const ProviderGoogle Provider = "google"

// ProviderYandex is Yandex Disk; a copy of the platform/oauth provider name
// and of the migrations' check constraints, like ProviderGoogle.
const ProviderYandex Provider = "yandex"

// BackedUp is the result of a finished cloud upload, as Syncs.MarkBackedUp
// records it.
type BackedUp struct {
	ExpectedStatus BackupStatus
	// Provider is the cloud the file was uploaded to.
	Provider Provider
	// RemoteID is the file's id in that cloud.
	RemoteID string
	// StartVersion is the meta_version read when the upload started; a different
	// current version means the title or category changed meanwhile.
	StartVersion int
	// Pages is the PDF's page count; 0 means unknown, keep the stored one.
	Pages int
	// NeedsPlacement means the provider recovered a verified copy at a different name.
	NeedsPlacement bool
	// Generation is the connection's generation when the upload started: the
	// result is recorded, with the account of that connection, only while it is
	// still current (else ErrBindingChanged).
	Generation int64
}

// BackupReason says why a cloud upload failed.
type BackupReason string

// Reasons a cloud upload failed, stored in Document.BackupReason.
const (
	// BackupReasonQuota: the user's Google Drive is full.
	BackupReasonQuota BackupReason = "quota"
	// BackupReasonRevoked: storage access was revoked.
	BackupReasonRevoked BackupReason = "revoked"
	// BackupReasonUnavailable: any other failure (service down, retries exhausted, stuck).
	BackupReasonUnavailable BackupReason = "unavailable"
	// BackupReasonManual requires the user to inspect Yandex Disk before taking action.
	BackupReasonManual BackupReason = "manual"
	// BackupReasonUncertain marks a Google Drive upload without a confirmed
	// result: the file may be there. A repeat looks for it first, so the user may
	// repeat it, but only to Google Drive. The account it was sent to is not
	// recorded: the repeat goes to the connected one.
	BackupReasonUncertain BackupReason = "uncertain"
	// BackupReasonIndependent records Yandex acknowledging a separate copy.
	BackupReasonIndependent BackupReason = "independent"
)

// Manual reports a Yandex Disk copy, made or possible, that the user must not
// upload again: the bot cannot tell it from another file.
func (r BackupReason) Manual() bool {
	return r == BackupReasonManual || r == BackupReasonIndependent
}

// SyncStatus tracks whether the remote file matches the document's title, category
// and content. It only matters for a backed-up document.
type SyncStatus string

// Cloud sync lifecycle.
const (
	SyncOK      SyncStatus = "ok"
	SyncPending SyncStatus = "pending"
	SyncFailed  SyncStatus = "failed"
	// SyncMissing means the remote file was deleted outside the bot.
	SyncMissing SyncStatus = "missing"
)

// SyncReasonRevoked is the SyncReason of a sync that failed because storage access was revoked.
const SyncReasonRevoked = "revoked"

// SyncReasonManual means the copy or intended change needs manual verification.
const SyncReasonManual = "manual"

// SyncReasonInFlight marks a committed remote-write claim. If its session
// disappears, the write may have happened or not (Document.PlaceRepeatable).
const SyncReasonInFlight = "in_flight"

// SyncReasonUncertain marks a write that may have happened or not. The user
// has to inspect the file unless the write may be repeated
// (Document.PlaceRepeatable).
const SyncReasonUncertain = "uncertain"

// Kind records how the file was sent, so it can be resent with the right method.
type Kind string

// How a file arrived.
const (
	KindPhoto    Kind = "photo"
	KindDocument Kind = "document"
)

// Document is a file the user sent, stored by its Telegram file_id. Until cloud storage
// is connected it lives only in Telegram (BackupStatus none).
type Document struct {
	ID             DocumentID
	UserID         UserID
	Status         Status
	Category       Category
	Title          string
	Kind           Kind
	TgFileID       string
	TgFileUniqueID string
	// RemoteID is the file's id in BackupProvider; both are set together, and
	// for a managed copy, or the reserved path of an independent attempt.
	RemoteID       string
	BackupProvider Provider
	// BackupAccount is the account that holds the copy, "" while unverified;
	// read only with RemoteID set (Binding.Copy).
	BackupAccount AccountKey
	// FileSize is the size in bytes, 0 if unknown.
	FileSize int64
	// PageCount is the number of pages of a PDF, 0 if unknown.
	PageCount int
	// Width and Height are the pixel size of an image, 0 if unknown.
	Width, Height int
	MIME          string
	BackupStatus  BackupStatus
	// BackupReason explains a failed backup (BackupReason*); "" when not failed or unknown.
	BackupReason BackupReason
	// SyncStatus is the state of the cloud copy relative to the row; SyncReason
	// explains a failed sync ("" or SyncReasonRevoked).
	SyncStatus SyncStatus
	SyncReason string
	// MetaVersion counts title, category and content changes.
	MetaVersion int
	// ContentDirty means the remote file content must be replaced.
	ContentDirty bool
	// MediaGroupID is the Telegram album the file arrived in, "" for a single file.
	MediaGroupID string
	// StatusMessageID is the status-message group the document belongs to, "" if none.
	StatusMessageID StatusMessageID
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// UploadRetryable reports that the document's upload failed and may be repeated
// to the user's chosen cloud ("" for none), once the connection to it can take it
// (Binding.CanUpload). A blind repeat could make a second file, so it may not when
// the upload left, or may have left, a separate copy on Yandex Disk; and one that
// may have left a file on Google Drive is repeated only there, where the file is
// looked for first. ClaimFailedForRetry has the same rule in SQL and decides at
// the moment of the retry; it also takes a backed-up document whose file is gone,
// which is no failed upload and is repeated from its card.
func (d Document) UploadRetryable(chosen Provider) bool {
	return d.BackupStatus == BackupFailed && !d.BackupReason.Manual() &&
		(d.BackupReason != BackupReasonUncertain || chosen == ProviderGoogle)
}

// PlaceRepeatable reports that the pending change of the document's copy may be
// sent again whatever became of the last attempt. On Google Drive a file keeps
// its id across a move or rename, so putting it in its place twice is the same as
// once. New content and Yandex Disk, where a file is its path, are not like that.
// ClaimRemoteSync and ClaimSyncFailed have the same rule in SQL.
func (d Document) PlaceRepeatable() bool {
	return d.BackupProvider == ProviderGoogle && !d.ContentDirty
}

// Syncing reports a backed-up document whose copy is being brought up to date.
func (d Document) Syncing() bool { return d.InDrive() && d.SyncStatus == SyncPending }

// SyncRetryable reports that the update of the document's copy failed and may be
// repeated by the user. ClaimSyncFailed decides at the moment of the retry.
func (d Document) SyncRetryable() bool {
	if !d.InDrive() || d.SyncStatus != SyncFailed {
		return false
	}
	switch d.SyncReason {
	case SyncReasonManual, SyncReasonInFlight:
		return false
	case SyncReasonUncertain:
		return d.PlaceRepeatable()
	}
	return true
}

// StatusMessage is the single Telegram message that tracks a batch of uploads.
type StatusMessage struct {
	ID         StatusMessageID
	UserID     UserID
	ChatID     int64
	MessageID  int
	CreatedAt  time.Time
	LastEditAt time.Time // last worker edit attempt across all processes
	Closed     bool
	Kind       StatusKind
}

// StatusKind distinguishes how a status message renders.
type StatusKind string

// Status kinds.
const (
	StatusSingle   StatusKind = "single"   // one uploading document, rendered as a live card
	StatusBatch    StatusKind = "batch"    // 2+ documents, rendered as a progress bar + category blocks
	StatusTransfer StatusKind = "transfer" // a bulk transfer/retry, rendered like a batch
)

// InDrive reports whether the document has been backed up to the user's cloud storage.
func (d Document) InDrive() bool { return d.BackupStatus == BackupBackedUp }

// Lost reports a backed-up document whose file is known to be gone from the cloud.
func (d Document) Lost() bool { return d.InDrive() && d.SyncStatus == SyncMissing }

// IncomingFile is a file just received from Telegram, before it is stored.
type IncomingFile struct {
	UserID       UserID
	Kind         Kind
	FileID       string
	FileUniqueID string
	Title        string
	// FileSize is the size in bytes, 0 if unknown.
	FileSize int64
	MIME     string
	// PageCount is the number of pages of a PDF, 0 if unknown.
	PageCount int
	// Width and Height are the pixel size of an image, 0 if unknown.
	Width, Height int
	// MediaGroupID is the Telegram album the file belongs to, "" for a single file.
	MediaGroupID string
}

// IntakeStats is what the intake limits look at, counted under the owner lock:
// the pending backlog, documents created after IntakeLimits.RecentSince, and the total.
type IntakeStats struct {
	Pending int
	Recent  int
	Total   int
}

// AdmissionOutcome is what intake decided about a received file.
type AdmissionOutcome string

// Admission outcomes.
const (
	AdmissionCreated        AdmissionOutcome = "created"          // stored as pending
	AdmissionDuplicate      AdmissionOutcome = "duplicate"        // the user already has this file
	AdmissionQuota          AdmissionOutcome = "quota"            // IntakeLimits.MaxTotal reached
	AdmissionRateLimited    AdmissionOutcome = "rate_limited"     // IntakeLimits.MaxRecent reached
	AdmissionTooManyPending AdmissionOutcome = "too_many_pending" // IntakeLimits.MaxPending reached
)

// Admission is the result of Repo.Admit. Doc is the new document for
// AdmissionCreated, the user's existing one for AdmissionDuplicate, and zero
// for a refusal.
type Admission struct {
	Outcome AdmissionOutcome
	Doc     Document
}
