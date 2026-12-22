package stickerbot

import (
	"context"
	"errors"
	"fmt"

	"github.com/alexe0110/most-app/internal/platform/admission"
)

// SetStickerCover makes a sticker of the user's sticker pack the pack's cover.
// Telegram keeps the cover, the database stores nothing of it. The set is read
// first: the sticker may have been removed since the user sent it
// (ErrStickerGone).
func (s *Service) SetStickerCover(ctx context.Context, u User, setName, uniqueID string) (Pack, error) {
	reservation, err := s.media.Reserve(ctx, string(u.ID), admission.Single)
	if err != nil {
		return Pack{}, err
	}
	defer reservation.Cancel()
	unlock, err := s.locks.lock(ctx, u.ID)
	if err != nil {
		return Pack{}, err
	}
	defer unlock()

	p, err := s.OwnPack(ctx, u, setName)
	if err != nil {
		return Pack{}, err
	}
	if p.Kind != KindStickers {
		return Pack{}, ErrCoverKind
	}
	set, err := s.readSet(ctx, u, p)
	if err != nil {
		return Pack{}, err
	}
	sticker, ok := set.Sticker(uniqueID)
	if !ok {
		return Pack{}, ErrStickerGone
	}
	ctx, release, err := reservation.Acquire(ctx)
	if err != nil {
		return Pack{}, err
	}
	defer release()

	data, err := s.files.Download(ctx, sticker.FileID)
	if err != nil {
		return Pack{}, err
	}
	png, err := s.conv.Cover(ctx, data)
	if err != nil {
		return Pack{}, fmt.Errorf("convert cover: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return Pack{}, fmt.Errorf("set cover: %w", err) // nothing sent yet
	}
	return p, s.settleCover(ctx, u, p, s.sets.SetStickerCover(ctx, u.TgID, p.Name, png))
}

// SetMosaicCover makes a tile of a mosaic its cover; tiles count from 1, row by
// row. The set is read now: the user may have edited it in @Stickers, and then
// the tile's place says nothing about the picture (ErrSetChanged).
func (s *Service) SetMosaicCover(ctx context.Context, u User, id PackID, tile int) (Pack, error) {
	unlock, err := s.locks.lock(ctx, u.ID)
	if err != nil {
		return Pack{}, err
	}
	defer unlock()

	p, err := s.Pack(ctx, u, id)
	if err != nil {
		return Pack{}, err
	}
	if p.Kind != KindMosaic {
		return Pack{}, ErrCoverKind
	}
	set, err := s.readSet(ctx, u, p)
	if err != nil {
		return Pack{}, err
	}
	if len(set.Stickers) != p.Grid.Tiles() || tile < 1 || tile > len(set.Stickers) || set.Stickers[tile-1].CustomEmojiID == "" {
		return Pack{}, ErrSetChanged
	}
	return p, s.settleCover(ctx, u, p, s.sets.SetEmojiCover(ctx, p.Name, set.Stickers[tile-1].CustomEmojiID))
}

// readSet reads the pack's set before a change that depends on its stickers; a
// set that is gone is forgotten with its pack: ErrSetGone.
func (s *Service) readSet(ctx context.Context, u User, p Pack) (Set, error) {
	set, err := s.sets.Get(ctx, p.Name)
	if errors.Is(err, ErrSetGone) {
		err = s.forgetGone(ctx, u, p)
	}
	if err != nil {
		return Set{}, fmt.Errorf("read sticker set: %w", err)
	}
	return set, nil
}

// ResetCover drops the pack's cover: Telegram shows the first sticker instead.
func (s *Service) ResetCover(ctx context.Context, u User, id PackID) (Pack, error) {
	unlock, err := s.locks.lock(ctx, u.ID)
	if err != nil {
		return Pack{}, err
	}
	defer unlock()

	p, err := s.Pack(ctx, u, id)
	if err != nil {
		return Pack{}, err
	}
	if p.Kind == KindMosaic {
		return p, s.settleCover(ctx, u, p, s.sets.SetEmojiCover(ctx, p.Name, ""))
	}
	return p, s.settleCover(ctx, u, p, s.sets.SetStickerCover(ctx, u.TgID, p.Name, nil))
}

// settleCover tells what an error of a cover call means: a refusal kept the
// old cover, a set that is gone is forgotten with its pack, and anything else
// leaves the outcome unknown, since the Bot API does not say which cover a set
// has.
func (s *Service) settleCover(ctx context.Context, u User, p Pack, err error) error {
	var rl *RateLimitedError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &rl):
		return fmt.Errorf("set cover: %w", err)
	case !definitive(err):
		return fmt.Errorf("set cover of %s: %w: %w", p.Name, ErrCoverUnconfirmed, err)
	case errors.Is(err, ErrSetGone):
		ctx, cancel := settleCtx(ctx)
		defer cancel()
		if _, getErr := s.sets.Get(ctx, p.Name); errors.Is(getErr, ErrSetGone) {
			return fmt.Errorf("set cover: %w", s.forgetGone(ctx, u, p))
		}
	}
	// Kept as text: a "bad image" or "gone" of this call is not the user's.
	return fmt.Errorf("set cover of %s: %w: %v", p.Name, ErrCoverRejected, err) //nolint:errorlint // see above
}
