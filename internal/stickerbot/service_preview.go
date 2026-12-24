package stickerbot

import (
	"context"
	"fmt"

	"github.com/alexe0110/most-app/internal/platform/admission"
)

// Preview is the sticker a picture will become, to look at before adding it.
type Preview struct {
	// PNG is the sticker on a background, since a photo shows no transparency:
	// white, or tinted if Style.Tinted.
	PNG []byte
	// Transparent is set when the sticker has transparent pixels, which PNG shows
	// in the color of the background.
	Transparent bool
	// CutOut is set when the sticker has both solid and clear pixels. For a
	// picture as it is that means an edge an outline can follow.
	CutOut bool
}

// PreviewSticker renders the sticker AddSticker would add and changes nothing.
// It takes no user lock, since it touches no pack; the picture is rendered
// again when it is added, so nobody has to keep its bytes.
func (s *Service) PreviewSticker(ctx context.Context, u User, pic Picture) (Preview, error) {
	ctx, release, err := s.media.Acquire(ctx, string(u.ID), admission.Single)
	if err != nil {
		return Preview{}, err
	}
	defer release()
	sticker, err := s.renderSticker(ctx, pic)
	if err != nil {
		return Preview{}, err
	}
	p, err := s.conv.Flatten(ctx, sticker, pic.Style)
	if err != nil {
		return Preview{}, fmt.Errorf("flatten sticker: %w", err)
	}
	return p, nil
}

// renderSticker makes the sticker of a picture, the same for its preview and for
// the pack. The caller holds a slot of the media budget.
func (s *Service) renderSticker(ctx context.Context, pic Picture) ([]byte, error) {
	data, err := s.files.Download(ctx, pic.FileID)
	if err != nil {
		return nil, err
	}
	png, err := s.conv.Sticker(ctx, data, pic.Style)
	if err != nil {
		return nil, fmt.Errorf("convert image: %w", err)
	}
	return png, nil
}
