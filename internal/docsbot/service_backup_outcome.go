package docsbot

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// This file is about uploads that ended without a stored copy: what the document
// remembers of them and the reason they are given up for.

// UploadSettleTime is how long a file sent to Google Drive without a clear answer
// may still turn up there. Until it is over a repeat only looks for the file:
// «not there» would not mean it can be sent again. The same reason and value as
// gdrive.folderReservationTTL, which the domain cannot import; the claim queries
// have it as an interval.
const UploadSettleTime = 2 * time.Minute

// settling reports that the file of doc's earlier upload may still be on its way
// to Google Drive. The last unclear end of an upload is the document's UpdatedAt.
// A process that died before it could record one leaves an older time; its job
// comes back only after the queue has missed it for longer than UploadSettleTime.
func (s *Service) settling(doc Document) bool {
	return doc.BackupStatus == BackupUploading && s.now().Sub(doc.UpdatedAt) < UploadSettleTime
}

// uploadFailed ends an attempt of doc that failed with cause and leaves the
// document in the state the result tells. repeated means that an attempt before
// this one may have sent the file. While it may be in Google Drive the document
// stays uploading, and an unclear end starts UploadSettleTime over; an attempt
// that sent nothing leaves the document queued as it found it.
func (s *Service) uploadFailed(ctx context.Context, doc Document, repeated bool, cause error) (BackupResult, error) {
	if errors.Is(cause, ErrStorageDisconnected) {
		// The disconnect has recorded the uploads it interrupted itself: those that
		// may have left a file are uncertain, and this changes nothing for them.
		return s.backupDropped(ctx, doc.UserID, doc.ID)
	}
	unclear := errors.Is(cause, ErrUploadUnclear)
	if doc.BackupStatus != BackupUploading || repeated && !unclear {
		return BackupResult{Doc: doc}, cause
	}
	to := BackupPending
	if unclear {
		to = BackupUploading
	}
	// The file may have landed even if shutdown canceled the job.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.repo.SetBackupStatus(ctx, doc.UserID, doc.ID, to); err != nil {
		if unclear {
			// The document will not tell the next attempt to wait, so the job has to.
			cause = fmt.Errorf("%w: %w", ErrUploadSettling, cause)
		}
		return BackupResult{Doc: doc}, fmt.Errorf("%w: record failed attempt: %w", cause, err)
	}
	doc.BackupStatus = to
	return BackupResult{Doc: doc}, cause
}

// backupDropped leaves the document in Telegram only, for an upload with no
// cloud to go to; the worker finishes silently.
func (s *Service) backupDropped(ctx context.Context, user UserID, id DocumentID) (BackupResult, error) {
	if err := s.repo.SetBackupStatus(ctx, user, id, BackupNone); err != nil {
		return BackupResult{}, fmt.Errorf("reset backup status: %w", err)
	}
	return BackupResult{Noop: true}, nil
}

// MarkBackupFailed records a terminal upload failure with its reason
// (BackupReason*; "" is stored as unknown and shown as unavailable).
func (s *Service) MarkBackupFailed(ctx context.Context, user UserID, id DocumentID, reason BackupReason) error {
	if err := s.repo.FailBackup(ctx, user, id, reason); err != nil {
		return fmt.Errorf("mark backup failed: %w", err)
	}
	return nil
}

// GiveUpReason is the reason of an upload to provider that is given up for cause,
// doc as its last attempt left it. While the document is uploading, a file may
// have reached the cloud, and that is worth more than the cause: forgotten, a
// repeat could send a second file, and deleting the document would leave the
// first one there without a word.
func GiveUpReason(doc Document, provider Provider, cause BackupReason) BackupReason {
	switch {
	case doc.BackupStatus != BackupUploading:
		return cause
	case provider == ProviderYandex:
		return BackupReasonManual
	}
	return BackupReasonUncertain
}
