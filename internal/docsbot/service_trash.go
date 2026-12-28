package docsbot

import (
	"context"
	"errors"
	"fmt"
)

// TrashRemote moves a deleted document's file in provider to the trash. It is
// the storage_trash worker's use case; a file that is already gone counts as
// done. A file in a cloud the user no longer chose, or in another account of
// it, is left there, as with no cloud at all: ErrStorageDisconnected, so the
// user is told the file stays. The user has moved on from that cloud or
// account, and its grant is not ours to use. An unverified Google file is
// trashed only once its owner proved to be the connection's account. An empty
// provider (a job queued before documents had one) is Google Drive.
func (s *Service) TrashRemote(ctx context.Context, user UserID, provider Provider, file RemoteRef) error {
	if provider == "" {
		provider = ProviderGoogle
	}
	if provider == ProviderYandex && file.DocID == "" {
		return ErrStorageManual
	}
	b, storage, err := s.binding(ctx, user)
	if err != nil {
		return err
	}
	if expected, ok := ExpectedBinding(ctx); ok && (expected.Provider != b.Provider || expected.Generation != b.Generation) {
		return ErrBindingChanged
	}
	if !matchesQueuedCloud(ctx, b) {
		return ErrStorageDisconnected
	}
	if _, queued := ctx.Value(queuedCloudKey{}).(*CloudTarget); queued {
		if file.DocID == "" {
			return ErrStorageManual
		}
		if _, err := s.repo.DocumentByID(ctx, user, file.DocID); err == nil {
			// This cleanup is authorized only by deletion of that document.
			return ErrStorageManual
		} else if !errors.Is(err, ErrNotFound) {
			return fmt.Errorf("verify deleted document: %w", err)
		}
		if provider == ProviderYandex {
			file.Account = b.Account
		}
	}
	if storage == nil || provider != b.Provider || b.Classify(provider, file.Account) == CopyOtherAccount {
		return ErrStorageDisconnected
	}
	ctx = WithBinding(ctx, b)
	if provider == ProviderYandex && b.Classify(provider, file.Account) != CopyOwn {
		return ErrStorageManual
	}
	if provider == ProviderGoogle && b.Classify(provider, file.Account) == CopyUnverified {
		_, own, err := s.ownerProof(ctx, user, b, storage, file)
		if errors.Is(err, ErrRemoteTrashed) {
			// Already there, perhaps by an attempt whose answer was lost.
			return nil
		}
		if err != nil {
			return err
		}
		if !own {
			return ErrStorageDisconnected
		}
	}
	err = storage.Trash(ctx, user, file)
	switch {
	case err == nil, errors.Is(err, ErrRemoteMissing):
		return nil
	case provider == ProviderGoogle, errors.Is(err, ErrStorageRevoked), errors.Is(err, ErrStorageDisconnected):
		// Trashing by id is the same done twice, so the worker may repeat it.
		return fmt.Errorf("trash remote file: %w", err)
	}
	return fmt.Errorf("%w: %w", ErrStorageManual, err)
}
