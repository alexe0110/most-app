package docsbot

import (
	"context"
	"errors"
	"fmt"
)

// Storages are the clouds the service can store documents in, by provider. A
// user keeps documents in one of them at a time: the chosen one
// (Repo.CloudBinding). A document backed up to another cloud stays there,
// untouched: it is neither synced nor trashed.
type Storages map[Provider]Storage

// binding returns the user's chosen cloud with its connection, and its storage.
// A cloud this build has no storage for cannot be acted on, which is the same
// as choosing none: the zero Binding and a nil Storage.
func (s *Service) binding(ctx context.Context, user UserID) (Binding, Storage, error) {
	b, err := s.repo.CloudBinding(ctx, user)
	if err != nil {
		return Binding{}, nil, fmt.Errorf("cloud binding: %w", err)
	}
	st, ok := s.storages[b.Provider]
	if b.Provider == "" || !ok {
		return Binding{}, nil, nil
	}
	return b, st, nil
}

// ownerLookupError distinguishes a provider failure from a failed local
// read or write in the same ownership check.
type ownerLookupError struct{ error }

func (e *ownerLookupError) Unwrap() error { return e.error }

// ownerProof asks the provider who owns a copy and compares it with the
// binding's account. owner is that account's key, own whether it is the
// binding's. A connection whose account is not known yet is read once more:
// the lookup itself refreshed the token, which learns a Google account. A
// missing file gives no proof of ownership; one in the trash is ErrRemoteTrashed.
func (s *Service) ownerProof(ctx context.Context, user UserID, b Binding, storage Storage, file RemoteRef) (owner AccountKey, own bool, err error) {
	owner, err = storage.Owner(ctx, user, file)
	if errors.Is(err, ErrRemoteTrashed) {
		return "", false, ErrRemoteTrashed
	}
	if errors.Is(err, ErrRemoteMissing) {
		return "", false, ErrAccountUnknown
	}
	if err != nil {
		return "", false, &ownerLookupError{fmt.Errorf("copy owner: %w", err)}
	}
	if b.Account == "" {
		cur, _, err := s.binding(ctx, user)
		if err != nil {
			return "", false, err
		}
		if cur.Provider != b.Provider || cur.Generation != b.Generation || !cur.Active {
			return "", false, ErrBindingChanged
		}
		b.Account = cur.Account
	}
	if b.Account == "" || owner == "" {
		return "", false, ErrAccountUnknown
	}
	return owner, owner == b.Account, nil
}

// proveCopy settles an unverified Google copy before the bot changes it: the
// owner's account is recorded on the document (BindCopy, fenced by the
// generation), so the copy is the connection's own or another account's from
// now on. own reports the first. Yandex cannot tell an owner; its copies stay
// unverified and keep their own safeguards.
func (s *Service) proveCopy(ctx context.Context, user UserID, b Binding, storage Storage, doc Document) (own bool, err error) {
	ref := RemoteRef{DocID: doc.ID, RemoteID: doc.RemoteID}
	owner, own, err := s.ownerProof(ctx, user, b, storage, ref)
	if errors.Is(err, ErrRemoteTrashed) {
		return false, ErrAccountUnknown // gone for the document, like a missing file
	}
	if err != nil {
		return false, err
	}
	if doc.BackupAccount != "" {
		return own && owner == doc.BackupAccount, nil
	}
	bound, err := s.repo.BindCopy(ctx, user, doc.ID, CopyBinding{
		Provider: doc.BackupProvider, RemoteID: doc.RemoteID, Account: owner, Generation: b.Generation,
	})
	if err != nil {
		return false, fmt.Errorf("bind copy: %w", err)
	}
	if !bound {
		// The copy changed, was bound meanwhile, or a new consent came: decide again.
		return false, ErrBindingChanged
	}
	return own, nil
}

// needsProof reports whether changing the copy first needs proof of its owner:
// an unverified copy on Google Drive, the one cloud that can tell.
func needsProof(b Binding, doc Document) bool {
	return doc.BackupProvider == ProviderGoogle && b.Copy(doc) == CopyUnverified
}
