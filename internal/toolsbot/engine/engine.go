package engine

import (
	"context"
	"errors"
	"fmt"

	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/fileop"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

// Converter implements toolsbot.Converter.
type Converter struct{}

var _ toolsbot.Converter = Converter{}

// PhotosToPDF puts each image on its own page.
func (Converter) PhotosToPDF(ctx context.Context, images [][]byte) (toolsbot.File, error) {
	res, err := fileop.PhotosToPDF(ctx, images)
	return file("photos to pdf", res, err)
}

// Compress makes a JPG of at most maxBytes, if it can.
func (Converter) Compress(ctx context.Context, image []byte, maxBytes int) (toolsbot.File, error) {
	res, err := fileop.Compress(ctx, image, maxBytes, convert.JPEG)
	return file("compress", res, err)
}

// ToJPG converts an image to JPG.
func (Converter) ToJPG(ctx context.Context, image []byte) (toolsbot.File, error) {
	res, err := fileop.ToJPG(ctx, image)
	return file("to jpg", res, err)
}

// file is the domain's view of what an operation of fileop returned.
func file(op string, res fileop.Result, err error) (toolsbot.File, error) {
	if err != nil {
		return toolsbot.File{}, fmt.Errorf("%s: %w", op, domainErr(err))
	}
	return toolsbot.File{Data: res.Data, Pages: res.Pages}, nil
}

func domainErr(err error) error {
	switch {
	case errors.Is(err, convert.ErrUnsupportedFormat):
		return toolsbot.ErrUnsupported
	case errors.Is(err, convert.ErrImageTooLarge):
		return toolsbot.ErrImageTooLarge
	case errors.Is(err, convert.ErrFileTooLarge):
		return toolsbot.ErrFileTooLarge
	case errors.Is(err, convert.ErrOutputTooLarge):
		return toolsbot.ErrResultTooLarge
	case errors.Is(err, convert.ErrTimeout):
		return toolsbot.ErrTimeout
	case errors.Is(err, fileop.ErrNoGain):
		return toolsbot.ErrNoGain
	}
	return err
}
