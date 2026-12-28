package docsbot

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/alexe0110/most-app/internal/platform/admission"
)

// backupIndependent reserves the prepared path before handing bytes to Disk, so
// that whatever happens next the document remembers where its copy may be. The
// reservation goes only with a definite answer; without one the error is returned
// and the next attempt continues at the same path (resumeIndependent).
func (s *Service) backupIndependent(ctx context.Context, storage IndependentStorage, doc Document, upload StorageUpload, prepared PreparedUpload) (BackupResult, error) {
	id, user, locator := doc.ID, doc.UserID, prepared.File.ID
	reserved, err := s.repo.ReserveIndependent(ctx, user, id, IndependentReservation{Locator: locator, Version: doc.MetaVersion})
	if err != nil {
		return BackupResult{}, fmt.Errorf("reserve independent upload: %w", err)
	}
	if !reserved {
		current, err := s.repo.DocumentByID(ctx, user, id)
		switch {
		case errors.Is(err, ErrNotFound):
			return BackupResult{Noop: true}, nil
		case err != nil:
			return BackupResult{}, fmt.Errorf("reload independent upload: %w", err)
		case current.BackupReason.Manual():
			return BackupResult{Doc: current}, nil
		case current.InDrive() || current.MetaVersion == doc.MetaVersion:
			return BackupResult{Noop: true}, nil
		default:
			return BackupResult{}, ErrUploadChanged
		}
	}
	err = storage.PutIndependent(ctx, user, prepared, upload)
	doc.BackupStatus, doc.BackupReason = BackupFailed, BackupReasonManual
	doc.RemoteID, doc.BackupProvider, doc.BackupAccount = locator, ProviderYandex, upload.Account
	switch { // any other error leaves the reservation
	case errors.Is(err, ErrIndependentCopy):
		return s.finishIndependent(ctx, doc, BackupReasonIndependent)
	case errors.Is(err, ErrStorageFull):
		return s.finishIndependent(ctx, doc, BackupReasonQuota)
	case errors.Is(err, ErrUploadRefused):
		resultCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if releaseErr := s.repo.ReleaseIndependent(resultCtx, user, id, locator); releaseErr != nil {
			return BackupResult{}, fmt.Errorf("release independent upload: %w", releaseErr)
		}
	}
	return BackupResult{}, fmt.Errorf("independent upload: %w", err)
}

// resumable reports an upload whose result was not learned: the path it
// reserved, in the account it was sent to, is still the one to look at.
func resumable(doc Document, b Binding) bool {
	return doc.BackupReason == BackupReasonManual && doc.RemoteID != "" &&
		doc.BackupProvider == ProviderYandex && b.Provider == ProviderYandex &&
		doc.BackupAccount != "" && doc.BackupAccount == b.Account
}

// resumeIndependent continues an upload whose result an earlier attempt did not
// learn. Until the copy is confirmed the document keeps its reservation, and no
// other path is ever used: a second copy takes the user moving the first one away
// between the attempts.
func (s *Service) resumeIndependent(ctx context.Context, storage IndependentStorage, doc Document) (BackupResult, error) {
	ctx, release, err := s.media.Acquire(ctx, string(doc.UserID), admission.Single)
	if err != nil {
		return BackupResult{}, err
	}
	defer release()
	data, mime, err := s.files.Download(ctx, doc.TgFileID)
	if errors.Is(err, ErrFileTooLarge) {
		return BackupResult{}, ErrStorageManual // nothing to compare the copy with
	}
	if err != nil {
		return BackupResult{}, fmt.Errorf("download file: %w", err)
	}
	if pages := s.countPages(ctx, doc, mime, data); pages > 0 {
		doc.PageCount = pages
	}
	err = storage.ResumeIndependent(ctx, doc.UserID, doc.RemoteID, StorageUpload{
		Category: doc.Category, Name: RemoteName(doc.Title, doc.MIME, doc.Kind), MIME: mime, Data: data,
		DocID: string(doc.ID), Account: doc.BackupAccount,
	})
	switch {
	case errors.Is(err, ErrIndependentCopy):
		return s.finishIndependent(ctx, doc, BackupReasonIndependent)
	case errors.Is(err, ErrStorageDisconnected):
		return BackupResult{Doc: doc}, nil // the bot cannot look any more; the user can
	}
	return BackupResult{}, fmt.Errorf("resume independent upload: %w", err)
}

// finishIndependent records the definite result of doc's reserved upload, even
// if the job was canceled meanwhile.
func (s *Service) finishIndependent(ctx context.Context, doc Document, reason BackupReason) (BackupResult, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	result := IndependentResult{Locator: doc.RemoteID, Reason: reason, Pages: doc.PageCount, Version: doc.MetaVersion}
	if err := s.repo.FinishIndependent(ctx, doc.UserID, doc.ID, result); err != nil {
		return BackupResult{}, fmt.Errorf("record independent upload: %w", err)
	}
	doc.BackupReason = reason
	if !reason.Manual() {
		doc.RemoteID, doc.BackupProvider, doc.BackupAccount = "", "", ""
	}
	return BackupResult{Doc: doc}, nil
}
