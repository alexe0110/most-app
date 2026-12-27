package docsbot

import "errors"

// Domain errors. Adapters translate their own errors into these (e.g.
// pgx.ErrNoRows → ErrNotFound); the channel adapter decides what to show.
var (
	// ErrStorageChanged means a different connection won during disconnect.
	ErrStorageChanged = errors.New("storage connection changed")
	// ErrNotFound means the user has no such document.
	ErrNotFound = errors.New("document not found")
	// ErrUnknownCategory means the category is not one of KnownCategories.
	ErrUnknownCategory = errors.New("unknown category")
	// ErrEmptyTitle means a rename was given a blank title.
	ErrEmptyTitle = errors.New("empty title")
	// ErrTitleTooLong means a rename was given a title above MaxTitleRunes.
	ErrTitleTooLong = errors.New("title too long")
	// ErrFileTooLarge means the file is above Telegram's download limit, so it cannot be backed up to the cloud.
	ErrFileTooLarge = errors.New("file too large for storage")
	// ErrStorageRevoked means the user's cloud storage access was revoked; they must reconnect.
	ErrStorageRevoked = errors.New("storage access revoked")
	// ErrStorageFull means the user's cloud storage has no free space left; retrying will not help.
	ErrStorageFull = errors.New("storage full")
	// ErrStorageManual means an attempt needs manual recovery before further writes.
	ErrStorageManual = errors.New("storage requires manual recovery")
	// ErrIndependentCopy means storage acknowledged a copy without a verified link.
	ErrIndependentCopy = errors.New("independent copy created")
	// ErrUploadRefused means storage answered that it did not take the file: nothing was stored.
	ErrUploadRefused = errors.New("upload refused by storage")
	// ErrUploadUnclear means an upload to Google Drive failed, but its file may be
	// there. The cause, if it matters, is in the chain.
	ErrUploadUnclear = errors.New("uploaded file may be in storage")
	// ErrUploadSettling means a file sent before is not known to be in storage, but
	// may still appear there: nothing may be sent for UploadSettleTime.
	ErrUploadSettling = errors.New("earlier upload may still land")
	// ErrStorageDisconnected means the user turned cloud storage off themselves; the document
	// falls back to Telegram-only: no failure, no reconnect prompt.
	ErrStorageDisconnected = errors.New("storage access disconnected by user")
	// ErrNotRetryable means a retry was asked for a document that is not in the
	// failed state (already retried, in flight, done) or is not the user's.
	ErrNotRetryable = errors.New("backup not retryable")
	// ErrCloudNotReady means an upload cannot start under the user's connection:
	// no cloud is connected, its access is lost, its account is not known
	// (Binding.CanUpload), or the connection has just changed. Nothing was queued.
	ErrCloudNotReady = errors.New("cloud connection not ready for uploads")
	// ErrCopyElsewhere means a lost file was not in the account connected now, or
	// it is not known whose it was: it is not uploaded again under this connection.
	ErrCopyElsewhere = errors.New("copy is not of the connected account")
	// ErrBindingChanged means the cloud connection got a new consent while work
	// under the old one was in flight: its outcome is not recorded, and the work
	// runs again under the new connection.
	ErrBindingChanged = errors.New("cloud connection changed")
	// ErrUploadChanged means the document changed after preparing a cloud upload.
	ErrUploadChanged = errors.New("document changed before upload")
	// ErrAccountUnknown means the account of the cloud connection is not known
	// yet, so a copy's owner cannot be compared with it; a retry may know it.
	ErrAccountUnknown = errors.New("cloud account unknown")
	// ErrRemoteMissing means the file is gone from the user's cloud storage.
	ErrRemoteMissing = errors.New("remote file missing")
	// ErrRemoteTrashed means the file is in the trash of the user's cloud storage.
	ErrRemoteTrashed = errors.New("remote file in the trash")
	// ErrDuplicateFile means another document of the user already has this
	// Telegram file (unique file id), e.g. a replacement raced with a save.
	ErrDuplicateFile = errors.New("duplicate file")
	// ErrRevokeIncomplete means the user's data was removed locally but revoking
	// cloud storage access failed; callers treat it as success and only log it.
	ErrRevokeIncomplete = errors.New("storage revoke incomplete")
	// ErrFeedbackNotFound means no feedback message of a known user sits under that id.
	ErrFeedbackNotFound = errors.New("feedback message not found")
	// ErrExpiryFormat means an expiry date is not written as Д.М.ГГГГ.
	ErrExpiryFormat = errors.New("expiry date format")
	// ErrExpiryNoSuchDate means an expiry date is not on the calendar (31.02).
	ErrExpiryNoSuchDate = errors.New("no such expiry date")
	// ErrExpiryPast means an expiry date is today or before: it must be at least tomorrow.
	ErrExpiryPast = errors.New("expiry date not in the future")
	// ErrExpiryTooFar means an expiry date is more than MaxExpiryYears ahead.
	ErrExpiryTooFar = errors.New("expiry date too far")
	// ErrLeadUnavailable means a reminder lead is not offered for the date: not
	// one of ReminderLeads, or its moment has already passed.
	ErrLeadUnavailable = errors.New("reminder lead unavailable")
	// ErrChatUnreachable means Telegram refuses to deliver to the user (bot
	// blocked, account deactivated): retrying will not help.
	ErrChatUnreachable = errors.New("chat unreachable")
)

// ErrCloudBusy means another process owns the operation or lock capacity is full.
var ErrCloudBusy = errors.New("cloud operation busy")
