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

// DeleteSticker removes a sticker, named by its unique id, from one of the
// user's packs and returns the pack with its new count. Removing the last
// sticker deletes the set in Telegram, so the pack is forgotten then. Of
// several same stickers one is removed, or it is ErrDeleteUnconfirmed.
func (s *Service) DeleteSticker(ctx context.Context, u User, setName, uniqueID string) (Pack, error) {
	return s.removeSticker(ctx, u, setName, uniqueID, false)
}

// UndoAdd is DeleteSticker for a sticker AddSticker returned. If the set has
// since got the same sticker again, nothing is removed: ErrStickerCopies.
func (s *Service) UndoAdd(ctx context.Context, u User, setName, uniqueID string) (Pack, error) {
	return s.removeSticker(ctx, u, setName, uniqueID, true)
}

// removeSticker looks the sticker up in the set as it is now: the user may have
// changed it since the button was shown, and a file id may be outdated.
func (s *Service) removeSticker(ctx context.Context, u User, setName, uniqueID string, onlyCopy bool) (Pack, error) {
	unlock, err := s.locks.lock(ctx, u.ID)
	if err != nil {
		return Pack{}, err
	}
	defer unlock()

	p, err := s.OwnPack(ctx, u, setName)
	if err != nil {
		return Pack{}, err
	}
	set, err := s.readSet(ctx, u, p)
	if err != nil {
		return Pack{}, err
	}
	st, ok := set.Sticker(uniqueID)
	copies := set.copies(uniqueID)
	switch {
	case !ok:
		return Pack{}, ErrStickerGone
	case onlyCopy && copies > 1:
		return Pack{}, ErrStickerCopies
	case ctx.Err() != nil:
		return Pack{}, fmt.Errorf("delete sticker: %w", ctx.Err()) // nothing sent yet
	}
	err = s.sets.DeleteSticker(ctx, st.FileID)
	switch {
	case errors.Is(err, ErrStickerGone):
		return Pack{}, s.stickerGone(ctx, u, p, err)
	case err != nil && definitive(err):
		return Pack{}, fmt.Errorf("delete sticker: %w", err)
	case err != nil:
		// The rest settles what Telegram may have done, whatever becomes of
		// the request.
		var cancel context.CancelFunc
		ctx, cancel = settleCtx(ctx)
		defer cancel()
		if err := s.settleDelete(ctx, p.Name, uniqueID, copies, err); err != nil {
			return Pack{}, err
		}
	}
	p, _, gone := s.syncCount(ctx, u, p, len(set.Stickers)-1)
	if !gone {
		return p, nil
	}
	if err := s.repo.DeletePack(ctx, u.ID, p.ID); err != nil {
		return Pack{}, fmt.Errorf("forget empty pack: %w", err)
	}
	p.Count = 0
	return p, nil
}

// settleDelete reads the set back after a delete that got no clear answer: one
// copy fewer than before, or no set at all, means Telegram deleted the sticker.
// Otherwise deleteErr stands: the request may still land. Repeating is safe for
// a sticker that was the only one of its kind, since it is looked up again. With
// copies a late delete and a repeated one would take two of them, so that is
// ErrDeleteUnconfirmed.
func (s *Service) settleDelete(ctx context.Context, name, uniqueID string, copies int, deleteErr error) error {
	set, err := s.sets.Get(ctx, name)
	if errors.Is(err, ErrSetGone) || (err == nil && set.copies(uniqueID) < copies) {
		s.log.WarnContext(ctx, "sticker deleted despite an error", "set", name, "err", deleteErr)
		return nil
	}
	if copies > 1 {
		deleteErr = fmt.Errorf("%w: %w", ErrDeleteUnconfirmed, deleteErr)
	}
	if err != nil {
		return fmt.Errorf("delete sticker: %w; read back: %w", deleteErr, err)
	}
	return fmt.Errorf("delete sticker: %w", deleteErr)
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
