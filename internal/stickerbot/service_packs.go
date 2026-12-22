package stickerbot

import (
	"context"
	"errors"
	"fmt"
)

// Packs lists the user's newest packs, MaxListedPacks at most.
func (s *Service) Packs(ctx context.Context, u User) ([]Pack, error) {
	ps, err := s.repo.Packs(ctx, u.ID, MaxListedPacks)
	if err != nil {
		return nil, fmt.Errorf("list packs: %w", err)
	}
	return ps, nil
}

// Pack finds one of the user's packs; ErrNotFound if it is not theirs or deleted.
func (s *Service) Pack(ctx context.Context, u User, id PackID) (Pack, error) {
	p, err := s.repo.Pack(ctx, u.ID, id)
	if err != nil {
		return Pack{}, fmt.Errorf("pack: %w", err)
	}
	return p, nil
}

// MakeCurrent sends the next stickers to a sticker pack; it cancels a pending
// /newpack, since the user picked where stickers go.
func (s *Service) MakeCurrent(ctx context.Context, u User, id PackID) (Pack, error) {
	unlock, err := s.locks.lock(ctx, u.ID)
	if err != nil {
		return Pack{}, err
	}
	defer unlock()

	if err := s.repo.SetCurrentPack(ctx, u.ID, id); err != nil {
		return Pack{}, fmt.Errorf("make pack current: %w", err)
	}
	return s.Pack(ctx, u, id)
}

// DeletePack deletes the set in Telegram and forgets the pack. Stickers sent
// after deleting the current pack start a new one.
func (s *Service) DeletePack(ctx context.Context, u User, id PackID) (Pack, error) {
	unlock, err := s.locks.lock(ctx, u.ID)
	if err != nil {
		return Pack{}, err
	}
	defer unlock()

	p, err := s.repo.Pack(ctx, u.ID, id)
	if err != nil {
		return Pack{}, fmt.Errorf("pack: %w", err)
	}
	if err := s.sets.DeleteSet(ctx, p.Name); err != nil && !errors.Is(err, ErrSetGone) {
		return Pack{}, fmt.Errorf("delete sticker set: %w", err)
	}
	if err := s.repo.DeletePack(ctx, u.ID, id); err != nil {
		return Pack{}, fmt.Errorf("forget pack: %w", err)
	}
	return p, nil
}

// StartNewPack makes the next sticker start a pack with this title.
func (s *Service) StartNewPack(ctx context.Context, u User, title string) (string, error) {
	title, err := CleanTitle(title)
	if err != nil {
		return "", err
	}
	if err := s.setNextTitle(ctx, u, title); err != nil {
		return "", err
	}
	return title, nil
}

// CancelNewPack clears the pending title without changing the current pack.
func (s *Service) CancelNewPack(ctx context.Context, u User) error {
	return s.setNextTitle(ctx, u, "")
}

func (s *Service) setNextTitle(ctx context.Context, u User, title string) error {
	unlock, err := s.locks.lock(ctx, u.ID)
	if err != nil {
		return err
	}
	defer unlock()
	if err := s.repo.SetNextTitle(ctx, u.ID, title); err != nil {
		return fmt.Errorf("store pending title: %w", err)
	}
	return nil
}

// DeleteData forgets the user in this bot only: the pack list, the pending
// title and Pro. The packs stay in Telegram, they are the user's. Payments stay,
// unlinked, because a refund needs them. A new pack list starts the free mosaic
// count over: losing control of every pack costs more than three mosaics.
func (s *Service) DeleteData(ctx context.Context, u User) error {
	unlock, err := s.locks.lock(ctx, u.ID)
	if err != nil {
		return err
	}
	defer unlock()

	if err := s.repo.DeleteUserData(ctx, u.ID); err != nil {
		return fmt.Errorf("delete user data: %w", err)
	}
	return nil
}
