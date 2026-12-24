package imaging

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/color"
	"image/png"

	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// Telegram's limits for a static sticker or custom emoji file.
const (
	stickerSide = 512
	maxFileSize = 512 * 1024
)

// Widths of the outline on the finished sticker, in pixels. On a phone a sticker is
// about 200 points wide, so these are about 3 and 6 points there.
const (
	thinOutline  = 8
	thickOutline = 16
)

// maxPreviewSize fits any mosaic in full color: 50 tiles are 500 000 pixels of
// three bytes. It is far below the 10 MB Telegram takes as a photo.
const maxPreviewSize = 2 << 20

// Converter implements stickerbot.Converter.
type Converter struct{}

var _ stickerbot.Converter = Converter{}

// Sticker makes a static sticker PNG.
func (Converter) Sticker(ctx context.Context, data []byte, style stickerbot.Style) ([]byte, error) {
	out, err := convert.StickerPNG(ctx, data, specOf(style))
	if err != nil {
		return nil, mapErr("make sticker", err)
	}
	return out, nil
}

func specOf(style stickerbot.Style) convert.StickerSpec {
	spec := convert.StickerSpec{Side: stickerSide, MaxBytes: maxFileSize, Text: style.Text}
	switch style.Outline {
	case stickerbot.OutlineThin:
		spec.Outline = thinOutline
	case stickerbot.OutlineThick:
		spec.Outline = thickOutline
	}
	if style.Lettering == stickerbot.LetteringPlate {
		spec.Lettering = convert.LetteringPlate
	}
	return spec
}

// Flatten puts a finished sticker on the background of its preview.
func (Converter) Flatten(ctx context.Context, sticker []byte, style stickerbot.Style) (stickerbot.Preview, error) {
	back := color.Color(color.White)
	if style.Tinted() {
		// A calm gray-blue of middle lightness: white, black and bright colors all
		// stand out on it. The caption of the preview names it.
		back = color.NRGBA{R: 0x7c, G: 0x90, B: 0xa8, A: 0xff}
	}
	out, err := convert.FlattenPNG(ctx, sticker, back)
	if err != nil {
		return stickerbot.Preview{}, mapErr("flatten sticker", err)
	}
	return stickerbot.Preview{PNG: out.PNG, Transparent: out.Transparent, CutOut: out.CutOut}, nil
}

// MissingGlyphs lists the characters the font of the stickers lacks.
func (Converter) MissingGlyphs(text string) ([]rune, error) {
	missing, err := convert.MissingGlyphs(text)
	if err != nil {
		return nil, mapErr("find glyphs", err)
	}
	return missing, nil
}

// Size reads the image's dimensions from its header, as shown: a photo turned
// by EXIF has them swapped, like the picture Tiles cuts.
func (Converter) Size(ctx context.Context, data []byte) (int, int, error) {
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}
	w, h, err := convert.UprightSize(data)
	if err != nil {
		return 0, 0, mapErr("image size", err)
	}
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}
	return w, h, nil
}

// Tiles cuts the mosaic tiles.
func (Converter) Tiles(ctx context.Context, data []byte, g stickerbot.Grid) ([][]byte, error) {
	out, err := convert.TilesPNG(ctx, data, g.Cols, g.Rows, stickerbot.TileSize, maxFileSize)
	if err != nil {
		return nil, mapErr("cut tiles", err)
	}
	return out, nil
}

// TilesPreview draws the mosaic that Tiles cuts.
func (Converter) TilesPreview(ctx context.Context, data []byte, g stickerbot.Grid) ([]byte, bool, error) {
	out, transparent, err := convert.TilesPreviewPNG(ctx, data, g.Cols, g.Rows, stickerbot.TileSize, maxPreviewSize)
	if err != nil {
		return nil, false, mapErr("draw mosaic preview", err)
	}
	return out, transparent, nil
}

// Cover makes a sticker pack's cover. The result is checked against
// Telegram's contract: a cover it breaks must not reach the API.
func (Converter) Cover(ctx context.Context, data []byte) ([]byte, error) {
	out, err := convert.ThumbnailPNG(ctx, data, stickerbot.CoverSide, stickerbot.MaxCoverBytes)
	if err != nil {
		return nil, mapErr("make cover", err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		return nil, fmt.Errorf("check cover: %w", err)
	}
	if cfg.Width != stickerbot.CoverSide || cfg.Height != stickerbot.CoverSide || len(out) > stickerbot.MaxCoverBytes {
		return nil, fmt.Errorf("check cover: %d×%d, %d bytes", cfg.Width, cfg.Height, len(out))
	}
	return out, nil
}

func mapErr(op string, err error) error {
	switch {
	case errors.Is(err, convert.ErrUnsupportedFormat):
		return fmt.Errorf("%s: %w", op, stickerbot.ErrUnsupportedImage)
	case errors.Is(err, convert.ErrImageTooLarge):
		return fmt.Errorf("%s: %w", op, stickerbot.ErrImageTooLarge)
	case errors.Is(err, convert.ErrFileTooLarge):
		return fmt.Errorf("%s: %w", op, stickerbot.ErrFileTooLarge)
	case errors.Is(err, convert.ErrTextDoesNotFit):
		return fmt.Errorf("%s: %w", op, stickerbot.ErrTextDoesNotFit)
	default:
		return fmt.Errorf("%s: %w", op, err)
	}
}
