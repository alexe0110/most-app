package stickerbot

import (
	"context"
	"errors"
	"fmt"
)

// OwnPack finds the user's pack by its set name: a sticker the user sends from
// it gets a delete button instead of "add to my pack". ErrNotFound otherwise.
func (s *Service) OwnPack(ctx context.Context, u User, setName string) (Pack, error) {
	p, err := s.repo.PackByName(ctx, u.ID, setName)
	if err != nil {
		return Pack{}, fmt.Errorf("pack by name: %w", err)
	}
	return p, nil
}

// DeleteSticker removes a sticker from one of the user's packs and returns the
// pack with its new count. Removing the last sticker deletes the set in
// Telegram, so the pack is forgotten then.
func (s *Service) DeleteSticker(ctx context.Context, u User, setName, fileID string) (Pack, error) {
	unlock, err := s.locks.lock(ctx, u.ID)
	if err != nil {
		return Pack{}, err
	}
	defer unlock()

	p, err := s.repo.PackByName(ctx, u.ID, setName)
	if err != nil {
		return Pack{}, fmt.Errorf("pack by name: %w", err)
	}
	err = s.sets.DeleteSticker(ctx, fileID)
	if errors.Is(err, ErrStickerGone) {
		return Pack{}, s.stickerGone(ctx, u, p, err)
	}
	if err != nil {
		return Pack{}, fmt.Errorf("delete sticker: %w", err)
	}
	p, _, gone := s.syncCount(ctx, u, p, p.Count-1)
	if !gone {
		return p, nil
	}
	if err := s.repo.DeletePack(ctx, u.ID, p.ID); err != nil {
		return Pack{}, fmt.Errorf("forget empty pack: %w", err)
	}
	p.Count = 0
	return p, nil
}

// stickerGone settles a sticker Telegram no longer has. If its whole set is
// gone too (deleted in @Stickers), the pack is forgotten and the error is
// ErrSetGone; otherwise err stands.
func (s *Service) stickerGone(ctx context.Context, u User, p Pack, err error) error {
	if _, getErr := s.sets.Get(ctx, p.Name); !errors.Is(getErr, ErrSetGone) {
		return fmt.Errorf("delete sticker: %w", err)
	}
	return fmt.Errorf("delete sticker: %w", s.forgetGone(ctx, u, p))
}

// forgetGone forgets the pack of a set that reading confirmed as deleted; the
// result is ErrSetGone, unless forgetting fails.
func (s *Service) forgetGone(ctx context.Context, u User, p Pack) error {
	if err := s.repo.DeletePack(ctx, u.ID, p.ID); err != nil {
		return fmt.Errorf("forget deleted pack: %w", err)
	}
	return ErrSetGone
}
