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

// MosaicChoice is the mosaic to preview.
type MosaicChoice struct {
	FileID string
	Grid   Grid // zero: the service picks one of the offered
	// Width and Height are the picture's, known from its earlier preview; zero:
	// the service reads them.
	Width, Height int
}

// MosaicPreview is a mosaic to look at before making it.
type MosaicPreview struct {
	PNG           []byte // the tiles together, with the lines between them
	Grid          Grid
	Grids         []Grid // the grids to choose from, smallest first
	Width, Height int    // of the picture
	CropLoss      int    // percent of the picture that Grid leaves out
	// FreeLeft is how many free mosaics remain; -1 with Pro.
	FreeLeft int
}

// PreviewMosaic draws the mosaic MakeMosaic would make and changes nothing. The
// quota is only reported: a user without free mosaics may look at any grid too.
// It takes no user lock, since it touches no pack.
func (s *Service) PreviewMosaic(ctx context.Context, u User, c MosaicChoice) (MosaicPreview, error) {
	left, err := s.freeLeft(ctx, u)
	if err != nil {
		return MosaicPreview{}, err
	}
	ctx, release, err := s.media.Acquire(ctx, string(u.ID), admission.Single)
	if err != nil {
		return MosaicPreview{}, err
	}
	defer release()
	data, err := s.files.Download(ctx, c.FileID)
	if err != nil {
		return MosaicPreview{}, err
	}
	if c.Width <= 0 || c.Height <= 0 {
		if c.Width, c.Height, err = s.conv.Size(ctx, data); err != nil {
			return MosaicPreview{}, fmt.Errorf("image size: %w", err)
		}
	}
	grids := Grids(c.Width, c.Height)
	if c.Grid == (Grid{}) && len(grids) > 0 {
		c.Grid = defaultGrid(grids)
	}
	if !c.Grid.Valid() {
		return MosaicPreview{}, ErrBadGrid
	}
	png, err := s.conv.TilesPreview(ctx, data, c.Grid)
	if err != nil {
		return MosaicPreview{}, fmt.Errorf("draw mosaic: %w", err)
	}
	return MosaicPreview{
		PNG: png, Grid: c.Grid, Grids: grids, Width: c.Width, Height: c.Height,
		CropLoss: CropLoss(c.Width, c.Height, c.Grid), FreeLeft: left,
	}, nil
}

// CheckImage checks a document with an unrecognized MIME label before asking
// for an emoji. The slot is released before the user is asked to decide.
func (s *Service) CheckImage(ctx context.Context, u User, fileID string) error {
	ctx, release, err := s.media.Acquire(ctx, string(u.ID), admission.Single)
	if err != nil {
		return err
	}
	defer release()
	data, err := s.files.Download(ctx, fileID)
	if err != nil {
		return err
	}
	if _, _, err := s.conv.Size(ctx, data); err != nil {
		return fmt.Errorf("image size: %w", err)
	}
	return nil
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
