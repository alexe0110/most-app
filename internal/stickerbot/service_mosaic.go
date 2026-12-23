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
	PNG           []byte // the tiles together on white, with the lines between them
	Transparent   bool   // the tiles have transparent pixels, which PNG cannot show
	Grid          Grid
	Grids         []Grid // the grids to choose from, smallest first
	Width, Height int    // of the picture
	CropLoss      int    // percent of the picture that Grid leaves out
	// Takes is what the mosaic would take if made now; empty if there is nothing
	// left to make it with.
	Takes    UseSource
	FreeLeft int // free mosaics left; -1 with Pro
	PaidLeft int // mosaics left of the purchases, Pro or not
}

// PreviewMosaic draws the mosaic MakeMosaic would make and changes nothing. The
// quota is only reported: a user without free mosaics may look at any grid too.
// It takes no user lock, since it touches no pack.
func (s *Service) PreviewMosaic(ctx context.Context, u User, c MosaicChoice) (MosaicPreview, error) {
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
	png, transparent, err := s.conv.TilesPreview(ctx, data, c.Grid)
	if err != nil {
		return MosaicPreview{}, fmt.Errorf("draw mosaic: %w", err)
	}
	release()
	// Last: a purchase or a refund may come while the picture is drawn.
	now := s.now()
	allowance, err := s.allowance(ctx, u, now)
	if err != nil {
		return MosaicPreview{}, err
	}
	return MosaicPreview{
		PNG: png, Transparent: transparent, Grid: c.Grid, Grids: grids, Width: c.Width, Height: c.Height,
		CropLoss: CropLoss(c.Width, c.Height, c.Grid),
		Takes:    allowance.next(now), FreeLeft: allowance.freeLeft(now), PaidLeft: allowance.paidLeft(),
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

// MakeMosaic cuts the image into a grid of custom emoji and creates a set of
// them. shown is what the user was told the mosaic takes. ErrMosaicPending if
// the outcome is unknown: RecoverMosaic settles it later.
func (s *Service) MakeMosaic(ctx context.Context, u User, fileID string, g Grid, shown UseSource) (Mosaic, error) {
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

	// Only to refuse early: what the mosaic takes is decided when it is reserved,
	// right before its set is created.
	now := s.now()
	allowance, err := s.allowance(ctx, u, now)
	if err != nil {
		return Mosaic{}, err
	}
	if _, _, err := allowance.Choose(now, shown); err != nil {
		return Mosaic{}, err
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
	title := s.packTitle(s.titles.Mosaic, allowance.pro(now))
	p, err := s.createMosaic(ctx,
		NewSet{User: u.TgID, Kind: KindMosaic, Title: title, Stickers: stickers},
		NewUse{User: u.ID, Shown: shown, Title: title, Grid: g})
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

func (s *Service) allowance(ctx context.Context, u User, now time.Time) (Allowance, error) {
	a, err := s.repo.Allowance(ctx, u.ID, now)
	if err != nil {
		return Allowance{}, fmt.Errorf("mosaic allowance: %w", err)
	}
	return a, nil
}

// ProStatus is the user's plan.
type ProStatus struct {
	Until    time.Time // zero without Pro
	FreeLeft int       // -1 with Pro
	PaidLeft int       // mosaics left of the purchases, Pro or not
	Pending  int       // mosaics whose outcome is unknown yet
}

// Status reports the user's plan.
func (s *Service) Status(ctx context.Context, u User) (ProStatus, error) {
	now := s.now()
	a, err := s.allowance(ctx, u, now)
	if err != nil {
		return ProStatus{}, err
	}
	st := ProStatus{FreeLeft: a.freeLeft(now), PaidLeft: a.paidLeft(), Pending: a.Pending}
	if a.pro(now) {
		st.Until = a.ProUntil
	}
	return st, nil
}
