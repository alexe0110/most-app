package docsbot

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/alexe0110/most-app/internal/platform/admission"
)

// BackupResult is the outcome of a cloud upload attempt.
type BackupResult struct {
	Doc      Document
	Binding  *Binding
	TooLarge bool
	// Noop true means the worker should finish silently: there is nothing to do
	// (document gone or already backed up) and the user is not notified.
	Noop bool
	// OrphanTrashErr is set when the document was deleted mid-upload and trashing
	// the uploaded file failed: the file stays in the cloud as an orphan.
	OrphanTrashErr error
}

// Backup uploads a saved document to the user's chosen cloud. It is the upload_document
// worker's use case and is idempotent: an already backed-up document is a no-op.
// A file above the download limit is marked too_large and left in Telegram; a
// revoked grant returns ErrStorageRevoked and full cloud storage ErrStorageFull; transient errors are returned for retry.
// Without a chosen cloud, or once it is disconnected, the document drops back to
// Telegram-only silently.
func (s *Service) Backup(ctx context.Context, user UserID, id DocumentID) (result BackupResult, resultErr error) {
	doc, err := s.repo.DocumentByID(ctx, user, id)
	if errors.Is(err, ErrNotFound) {
		// Deleted while the job was queued: finish without retries.
		return BackupResult{Noop: true}, nil
	}
	if err != nil {
		return BackupResult{}, fmt.Errorf("load document: %w", err)
	}
	if doc.BackupStatus == BackupBackedUp || doc.BackupStatus == BackupTooLarge {
		return BackupResult{Doc: doc, Noop: true}, nil
	}
	b, storage, err := s.binding(ctx, user)
	if err != nil {
		return BackupResult{}, err
	}
	if !matchesQueuedCloud(ctx, b) {
		return BackupResult{Noop: true}, nil
	}
	defer func() {
		result.Binding = &b
		if result.Doc.ID == "" {
			result.Doc = doc
		}
	}()
	ctx = WithBinding(ctx, b)
	provider := b.Provider
	if resumable(doc, b) {
		if independent, ok := storage.(IndependentStorage); ok {
			return s.resumeIndependent(ctx, independent, doc)
		}
	}
	if doc.BackupReason.Manual() {
		// Repeat delivery after a lost result/notice must refresh the status
		// message but cannot issue another write.
		matches := provider == ProviderYandex && (doc.BackupAccount == "" || doc.BackupAccount == b.Account)
		return BackupResult{Doc: doc, Noop: !matches}, nil
	}
	if _, queued := ctx.Value(queuedCloudKey{}).(*CloudTarget); queued && doc.BackupStatus != BackupPending && doc.BackupStatus != BackupUploading {
		return BackupResult{Noop: true}, nil
	}
	if provider == "" {
		return s.backupDropped(ctx, user, id)
	}
	if provider == ProviderYandex && b.Active && b.Account == "" {
		return BackupResult{}, ErrAccountUnknown
	}
	if provider == ProviderYandex && doc.BackupStatus == BackupUploading {
		// An uploading legacy row may be the result of a crash before the
		// previous worker recorded its PUT; do not issue another write.
		return BackupResult{}, ErrStorageManual
	}
	ctx, release, err := s.media.Acquire(ctx, string(user), admission.Single)
	if err != nil {
		return BackupResult{}, err
	}
	defer release()
	startVersion := doc.MetaVersion
	// An attempt before this one may have sent the file and lost the answer.
	repeated := doc.BackupStatus == BackupUploading

	data, mime, err := s.files.Download(ctx, doc.TgFileID)
	if errors.Is(err, ErrFileTooLarge) {
		if err := s.repo.SetBackupStatus(ctx, user, id, BackupTooLarge); err != nil {
			return BackupResult{}, fmt.Errorf("mark too large: %w", err)
		}
		doc.BackupStatus = BackupTooLarge
		return BackupResult{Doc: doc, TooLarge: true}, nil
	}
	if err != nil {
		return BackupResult{}, fmt.Errorf("download file: %w", err)
	}

	// Do not bump updated_at here: a poisoned document that crashes every
	// attempt must still age out to failed via the sweeper's 24h backstop.
	if _, independent := storage.(IndependentStorage); !independent {
		if err := s.repo.MarkUploading(ctx, user, id, doc.BackupStatus); err != nil {
			return BackupResult{}, fmt.Errorf("mark uploading: %w", err)
		}
		doc.BackupStatus = BackupUploading
	}

	pages := s.countPages(ctx, doc, mime, data)
	name := RemoteName(doc.Title, doc.MIME, doc.Kind)
	upload := StorageUpload{Category: doc.Category, Name: name, MIME: mime, Data: data, DocID: string(id), Account: b.Account}
	var file RemoteFile
	if independent, ok := storage.(IndependentStorage); ok {
		prepared, prepareErr := independent.PrepareUpload(ctx, user, upload)
		if prepareErr == nil && prepared.Href != "" {
			if pages > 0 {
				doc.PageCount = pages
			}
			return s.backupIndependent(ctx, independent, doc, upload, prepared)
		}
		file, err = prepared.File, prepareErr
	} else {
		file, err = storage.Upload(ctx, user, upload)
	}
	if errors.Is(err, ErrCloudBusy) {
		// This attempt wrote nothing while the folder/grant lock was busy.
		if !repeated {
			if resetErr := s.repo.SetBackupStatus(ctx, user, id, BackupPending); resetErr != nil {
				return BackupResult{}, resetErr
			}
		}
		return BackupResult{}, err
	}
	if errors.Is(err, ErrStorageDisconnected) {
		return s.backupDropped(ctx, user, id)
	}
	if errors.Is(err, ErrStorageRevoked) || errors.Is(err, ErrStorageFull) {
		return BackupResult{}, err
	}
	if err != nil {
		return BackupResult{}, fmt.Errorf("upload to storage: %w", err)
	}

	queued, err := s.syncs.MarkBackedUp(ctx, user, id, BackedUp{
		Provider: provider, RemoteID: file.ID, StartVersion: startVersion, Pages: pages, NeedsPlacement: file.NeedsPlacement,
		Generation: b.Generation, ExpectedStatus: doc.BackupStatus,
	})
	if errors.Is(err, ErrNotFound) {
		// Deleted while the file was uploading: nobody references the file, so
		// trash it (best effort; a failure leaves an orphan the user can delete
		// and is reported to the worker to log).
		if _, checkErr := s.repo.DocumentByID(ctx, user, id); !errors.Is(checkErr, ErrNotFound) {
			return BackupResult{Noop: checkErr == nil}, checkErr
		}
		ref := RemoteRef{DocID: id, RemoteID: file.ID, Account: b.Account}
		return BackupResult{Noop: true, OrphanTrashErr: s.TrashRemote(ctx, user, provider, ref)}, nil
	}
	if err != nil {
		// ErrBindingChanged too: a new consent came during the upload; the file
		// stays where it went, and the retry uploads under the new connection.
		return BackupResult{}, fmt.Errorf("mark backed up: %w", err)
	}
	doc.BackupStatus = BackupBackedUp
	doc.RemoteID, doc.BackupProvider, doc.BackupAccount = file.ID, provider, b.Account
	if pages > 0 {
		doc.PageCount = pages
	}
	if queued {
		doc.SyncStatus = SyncPending
	}
	return BackupResult{Doc: doc}, nil
}

// backupDropped leaves the document in Telegram only, for an upload with no
// cloud to go to; the worker finishes silently.
func (s *Service) backupDropped(ctx context.Context, user UserID, id DocumentID) (BackupResult, error) {
	if err := s.repo.SetBackupStatus(ctx, user, id, BackupNone); err != nil {
		return BackupResult{}, fmt.Errorf("reset backup status: %w", err)
	}
	return BackupResult{Noop: true}, nil
}

// countPages counts a PDF's pages for the card; 0 means unknown (not a PDF, no
// counter configured, or the file could not be read). A failure is not an error:
// the page count is decoration and must not hold up the upload.
func (s *Service) countPages(ctx context.Context, doc Document, mime string, data []byte) int {
	if s.pages == nil || (doc.MIME != "application/pdf" && mime != "application/pdf") {
		return 0
	}
	n, err := s.pages.PageCount(ctx, data)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// MarkBackupFailed records a terminal upload failure with its reason
// (BackupReason*; "" is stored as unknown and shown as unavailable).
func (s *Service) MarkBackupFailed(ctx context.Context, user UserID, id DocumentID, reason BackupReason) error {
	if err := s.repo.FailBackup(ctx, user, id, reason); err != nil {
		return fmt.Errorf("mark backup failed: %w", err)
	}
	return nil
}

// GiveUpReason is the reason of an upload to provider that is given up without a result,
// doc as its last attempt saw it. Once the document was uploading, a file may have
// reached the cloud: that has to be remembered, or deleting the document would leave
// the file there without a word.
func GiveUpReason(doc Document, provider Provider) BackupReason {
	switch {
	case doc.BackupStatus != BackupUploading:
		return BackupReasonUnavailable
	case provider == ProviderYandex:
		return BackupReasonManual
	}
	return BackupReasonUncertain
}

// SweepResult summarizes one sweeper run.
type SweepResult struct {
	Busy     int
	Found    int
	Requeued int
	Failed   []StuckUpload
	// SyncsRequeued and SyncsFailed count documents whose cloud sync was stuck.
	SyncsRequeued int
	SyncsFailed   int
}

// SweepStuckUploads requeues uploads stuck mid-flight and fails the ones stuck
// for too long. Requeueing does not touch backup_status/updated_at, so the
// stuck-since clock keeps running; a live job dedups to a no-op.
func (s *Service) SweepStuckUploads(ctx context.Context) (SweepResult, error) {
	var res SweepResult
	now := s.now()
	rows, err := s.repo.StuckUploads(ctx, now.Add(-sweepStaleAfter), sweepBatch)
	if err != nil {
		return res, fmt.Errorf("list stuck uploads: %w", err)
	}
	res.Found = len(rows)
	for _, r := range rows {
		if err := s.sweepUpload(ctx, now, r, &res); err != nil {
			return res, err
		}
	}
	return s.sweepStuckSyncs(ctx, now, res)
}

func (s *Service) sweepUpload(ctx context.Context, now time.Time, r StuckUpload, res *SweepResult) error {
	ctx, release, err := s.LockCloudWork(ctx, r.User, r.ID)
	if errors.Is(err, ErrCloudBusy) {
		res.Busy++
		return nil
	}
	if err != nil {
		return err
	}
	defer release()
	if r.Binding != nil {
		ctx = WithBinding(ctx, *r.Binding)
	}
	doc, err := s.repo.DocumentByID(ctx, r.User, r.ID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if doc.UpdatedAt.After(r.UpdatedAt) || (doc.BackupStatus != BackupPending && doc.BackupStatus != BackupUploading) {
		return nil
	}
	if now.Sub(r.UpdatedAt) >= sweepFailAfter {
		var provider Provider
		if r.Binding != nil {
			provider = r.Binding.Provider
		}
		if err := s.repo.FailBackup(ctx, r.User, r.ID, GiveUpReason(doc, provider)); err != nil {
			if errors.Is(err, ErrBindingChanged) || errors.Is(err, ErrNotFound) {
				return nil
			}
			return err
		}
		res.Failed = append(res.Failed, r)
		return nil
	}
	if err := s.uploads.RequeueUpload(ctx, r.User, r.ID); err != nil {
		if errors.Is(err, ErrBindingChanged) || errors.Is(err, ErrNotFound) {
			return nil
		}
		return err
	}
	res.Requeued++
	return nil
}

// TransferSaved moves every saved document not yet backed up to the cloud, tracked by
// one transfer status message that takes over the given Telegram message. ok is
// false when there is nothing to transfer. A connection that cannot take the
// uploads returns ErrCloudNotReady: nothing is claimed then.
func (s *Service) TransferSaved(ctx context.Context, user UserID, chatID int64, messageID int) (StatusView, bool, error) {
	return s.startGroupedUpload(ctx, GroupedUpload{User: user, ChatID: chatID, MessageID: messageID, Claim: ClaimNotBackedUp})
}

// RetryBackup re-enqueues the cloud upload of a document that failed or whose
// file is gone from the cloud. Any other state (done, in flight, already
// retried) or a foreign document returns ErrNotRetryable; a connection that
// cannot take the upload returns ErrCloudNotReady; a lost file that was not in
// the connected account returns ErrCopyElsewhere. card is the message the retry
// was asked from: it becomes the document's live status (Uploads.RetryUpload).
func (s *Service) RetryBackup(ctx context.Context, user UserID, id DocumentID, card CardMessage) error {
	b, _, err := s.binding(ctx, user)
	if err != nil {
		return err
	}
	queued, err := s.claimAndRequeue(ctx, user, b, id, card)
	if err != nil {
		return err
	}
	if !queued {
		return ErrNotRetryable
	}
	return nil
}

// claimAndRequeue atomically moves a failed or a lost document to pending and
// queues its upload under b. queued is false when there is nothing to repeat;
// nothing is done then, and on ErrCloudNotReady and ErrCopyElsewhere.
func (s *Service) claimAndRequeue(ctx context.Context, user UserID, b Binding, id DocumentID, card CardMessage) (queued bool, err error) {
	doc, err := s.repo.DocumentByID(ctx, user, id)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	lost := doc.InDrive() && doc.SyncStatus == SyncMissing
	switch {
	case !lost && !doc.UploadRetryable():
		return false, nil
	case !b.CanUpload():
		return false, ErrCloudNotReady
	case lost && b.Copy(doc) != CopyOwn:
		return false, ErrCopyElsewhere
	}
	queued, err = s.uploads.RetryUpload(WithBinding(ctx, b), user, id, card)
	if errors.Is(err, ErrBindingChanged) {
		return false, ErrCloudNotReady
	}
	if err != nil {
		return false, fmt.Errorf("retry upload: %w", err)
	}
	return queued, nil
}

// RetryFailed re-queues every failed cloud upload under one transfer status
// message that takes over the given Telegram message. ok is false when nothing
// failed. ErrCloudNotReady is as in TransferSaved.
func (s *Service) RetryFailed(ctx context.Context, user UserID, chatID int64, messageID int) (StatusView, bool, error) {
	return s.startGroupedUpload(ctx, GroupedUpload{User: user, ChatID: chatID, MessageID: messageID, Claim: ClaimFailedUploads})
}

// startGroupedUpload claims, tracks and queues g's documents in one port call,
// under the connection it has checked, and returns the view to render. ok is
// false when nothing qualified. Claimed without a cloud to go to, the documents
// would stay «being uploaded».
func (s *Service) startGroupedUpload(ctx context.Context, g GroupedUpload) (StatusView, bool, error) {
	b, _, err := s.binding(ctx, g.User)
	if err != nil {
		return StatusView{}, false, err
	}
	if !b.CanUpload() {
		return StatusView{}, false, ErrCloudNotReady
	}
	id, ok, err := s.uploads.StartGroupedUpload(WithBinding(ctx, b), g)
	if errors.Is(err, ErrBindingChanged) {
		return StatusView{}, false, ErrCloudNotReady
	}
	if err != nil {
		return StatusView{}, false, fmt.Errorf("start grouped upload: %w", err)
	}
	if !ok {
		return StatusView{}, false, nil
	}
	v, err := s.StatusViewByID(ctx, g.User, id)
	if err != nil {
		return StatusView{}, false, err
	}
	return v, true, nil
}
