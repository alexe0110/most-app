package stickerbot

import (
	"context"
	"fmt"
	"time"

	"github.com/alexe0110/most-app/internal/platform/admission"
)

// Mosaic is a custom-emoji set made from one picture.
type Mosaic struct {
	Pack Pack
	// EmojiIDs are the tiles' custom emoji ids, row by row, to assemble the
	// picture in a message; empty if Telegram did not return the set.
	EmojiIDs []string
}

// MosaicOffer is what the user picks a mosaic size from.
type MosaicOffer struct {
	Grids []Grid
	// FreeLeft is how many free mosaics remain; -1 with Pro.
	FreeLeft int
}

// OfferMosaic reads the image's size and offers grids, after checking the
// free quota, so the user learns about the limit before picking a size.
func (s *Service) OfferMosaic(ctx context.Context, u User, fileID string) (MosaicOffer, error) {
	left, err := s.freeLeft(ctx, u)
	if err != nil {
		return MosaicOffer{}, err
	}
	if left == 0 {
		return MosaicOffer{}, ErrMosaicLimit
	}
	w, h, err := s.imageSize(ctx, u, fileID)
	if err != nil {
		return MosaicOffer{}, err
	}
	grids := Grids(w, h)
	if len(grids) == 0 {
		return MosaicOffer{}, ErrBadGrid
	}
	return MosaicOffer{Grids: grids, FreeLeft: left}, nil
}

// CheckImage checks a document with an unrecognized MIME label before asking
// for an emoji. The slot is released before the user is asked to decide.
func (s *Service) CheckImage(ctx context.Context, u User, fileID string) error {
	_, _, err := s.imageSize(ctx, u, fileID)
	return err
}

func (s *Service) imageSize(ctx context.Context, u User, fileID string) (int, int, error) {
	ctx, release, err := s.media.Acquire(ctx, string(u.ID), admission.Single)
	if err != nil {
		return 0, 0, err
	}
	defer release()
	data, err := s.files.Download(ctx, fileID)
	if err != nil {
		return 0, 0, err
	}
	w, h, err := s.conv.Size(ctx, data)
	if err != nil {
		return 0, 0, fmt.Errorf("image size: %w", err)
	}
	return w, h, nil
}

// MakeMosaic cuts the image into a grid of custom emoji and creates a set of them.
func (s *Service) MakeMosaic(ctx context.Context, u User, fileID string, g Grid) (Mosaic, error) {
	if !g.Valid() {
		return Mosaic{}, ErrBadGrid
	}
	reservation, err := s.media.Reserve(ctx, string(u.ID), admission.Batch)
	if err != nil {
		return Mosaic{}, err
	}
	defer reservation.Cancel()
	unlock, err := s.locks.lock(ctx, u.ID)
	if err != nil {
		return Mosaic{}, err
	}
	defer unlock()

	left, err := s.freeLeft(ctx, u)
	if err != nil {
		return Mosaic{}, err
	}
	if left == 0 {
		return Mosaic{}, ErrMosaicLimit
	}
	ctx, release, err := reservation.Acquire(ctx)
	if err != nil {
		return Mosaic{}, err
	}
	defer release()

	data, err := s.files.Download(ctx, fileID)
	if err != nil {
		return Mosaic{}, err
	}
	tiles, err := s.conv.Tiles(ctx, data, g)
	if err != nil {
		return Mosaic{}, fmt.Errorf("cut tiles: %w", err)
	}
	stickers := make([]InputSticker, len(tiles))
	for i, t := range tiles {
		stickers[i] = InputSticker{PNG: t, Emoji: []string{MosaicEmoji}}
	}
	title := s.packTitle(s.titles.Mosaic, left < 0)
	p, err := s.createPack(ctx,
		NewSet{User: u.TgID, Kind: KindMosaic, Title: title, Stickers: stickers},
		NewPack{User: u.ID, Grid: g}, false)
	if err != nil {
		return Mosaic{}, err
	}
	return Mosaic{Pack: p, EmojiIDs: s.emojiIDs(ctx, p.Name, len(tiles))}, nil
}

// emojiIDs reads the tiles' custom emoji ids; nil unless all are there.
func (s *Service) emojiIDs(ctx context.Context, name string, n int) []string {
	set, err := s.sets.Get(ctx, name)
	if err != nil {
		s.log.WarnContext(ctx, "read mosaic set", "err", err)
		return nil
	}
	if len(set.Stickers) != n {
		return nil
	}
	ids := make([]string, n)
	for i, st := range set.Stickers {
		if st.CustomEmojiID == "" {
			return nil
		}
		ids[i] = st.CustomEmojiID
	}
	return ids
}

// freeLeft is how many free mosaics the user has left, -1 with Pro.
func (s *Service) freeLeft(ctx context.Context, u User) (int, error) {
	set, err := s.repo.Settings(ctx, u.ID)
	if err != nil {
		return 0, fmt.Errorf("settings: %w", err)
	}
	now := s.now()
	if set.Pro(now) {
		return -1, nil
	}
	used, err := s.repo.MosaicsSince(ctx, u.ID, now.Add(-FreeWindow))
	if err != nil {
		return 0, fmt.Errorf("count mosaics: %w", err)
	}
	return max(0, FreeMosaics-used), nil
}

// ProStatus is what /pro shows.
type ProStatus struct {
	Until    time.Time // zero without Pro
	FreeLeft int       // -1 with Pro
}

// Status reports the user's plan.
func (s *Service) Status(ctx context.Context, u User) (ProStatus, error) {
	set, err := s.repo.Settings(ctx, u.ID)
	if err != nil {
		return ProStatus{}, fmt.Errorf("settings: %w", err)
	}
	if set.Pro(s.now()) {
		return ProStatus{Until: set.ProUntil, FreeLeft: -1}, nil
	}
	left, err := s.freeLeft(ctx, u)
	return ProStatus{FreeLeft: left}, err
}
