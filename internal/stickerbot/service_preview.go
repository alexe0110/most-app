package stickerbot

import (
	"context"
	"fmt"

	"github.com/alexe0110/most-app/internal/platform/admission"
)

// Preview is the sticker a picture will become, to look at before adding it.
type Preview struct {
	PNG []byte // the sticker on white: a photo shows no transparency
	// Transparent is set when the sticker has transparent pixels, which PNG
	// shows white.
	Transparent bool
}

// PreviewSticker renders the sticker AddSticker would add and changes nothing.
// It takes no user lock, since it touches no pack; the picture is rendered
// again when it is added, so nobody has to keep its bytes.
func (s *Service) PreviewSticker(ctx context.Context, u User, fileID string) (Preview, error) {
	ctx, release, err := s.media.Acquire(ctx, string(u.ID), admission.Single)
	if err != nil {
		return Preview{}, err
	}
	defer release()
	sticker, err := s.renderSticker(ctx, fileID)
	if err != nil {
		return Preview{}, err
	}
	png, transparent, err := s.conv.OnWhite(ctx, sticker)
	if err != nil {
		return Preview{}, fmt.Errorf("put sticker on white: %w", err)
	}
	return Preview{PNG: png, Transparent: transparent}, nil
}

// renderSticker makes the sticker of a Telegram file, the same for its preview
// and for the pack. The caller holds a slot of the media budget.
func (s *Service) renderSticker(ctx context.Context, fileID string) ([]byte, error) {
	data, err := s.files.Download(ctx, fileID)
	if err != nil {
		return nil, err
	}
	png, err := s.conv.Sticker(ctx, data)
	if err != nil {
		return nil, fmt.Errorf("convert image: %w", err)
	}
	return png, nil
}
