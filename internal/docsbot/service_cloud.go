package docsbot

import (
	"context"
	"fmt"
)

// Storages are the clouds the service can store documents in, by provider. A
// user keeps documents in one of them at a time: the chosen one
// (Repo.StorageProvider). A document backed up to another cloud stays there,
// untouched: it is neither synced nor trashed.
type Storages map[Provider]Storage

// chosen returns the user's chosen cloud and its storage, without checking that
// it is connected. It returns "" and a nil Storage when the user chose none, or a
// cloud this build has no storage for: such a choice cannot be acted on, which
// is the same as having none.
func (s *Service) chosen(ctx context.Context, user UserID) (Provider, Storage, error) {
	p, err := s.repo.StorageProvider(ctx, user)
	if err != nil {
		return "", nil, fmt.Errorf("storage provider: %w", err)
	}
	st, ok := s.storages[p]
	if p == "" || !ok {
		return "", nil, nil
	}
	return p, st, nil
}

// activeCloud returns the user's chosen cloud when it is connected, else "".
func (s *Service) activeCloud(ctx context.Context, user UserID) (Provider, error) {
	_, active, err := s.clouds(ctx, user)
	return active, err
}

// clouds returns the user's chosen cloud and, while it is connected, the same
// cloud as active ("" otherwise).
func (s *Service) clouds(ctx context.Context, user UserID) (chosen, active Provider, err error) {
	p, st, err := s.chosen(ctx, user)
	if err != nil || p == "" {
		return "", "", err
	}
	ok, err := st.Connected(ctx, user)
	if err != nil {
		return "", "", fmt.Errorf("storage status: %w", err)
	}
	if !ok {
		return p, "", nil
	}
	return p, p, nil
}
