package stickerbottest

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"slices"
	"sync"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

// FakeFiles downloads a file as its own id; Err fails every download.
type FakeFiles struct {
	Err error
	// Script, if set, scripts the method "Download"; a pointer, since the fake
	// is passed by value.
	Script *Script
}

var _ stickerbot.Files = FakeFiles{}

func (f FakeFiles) Download(ctx context.Context, fileID string) ([]byte, error) {
	if f.Script != nil {
		if err := f.Script.before(ctx, "Download"); err != nil {
			return nil, err
		}
	}
	if f.Err != nil {
		return nil, f.Err
	}
	return []byte(fileID), nil
}

// FakeConverter "converts" any image of W×H pixels; Err fails every call.
type FakeConverter struct {
	W, H int
	Err  error
	// Transparent makes every picture one with transparent pixels, CutOut one
	// with an edge for an outline.
	Transparent, CutOut bool
	// Script, if set, scripts the methods "Sticker", "Tiles" and
	// "TilesPreview"; a pointer, since the fake is passed by value.
	Script *Script
}

var _ stickerbot.Converter = FakeConverter{}

// before runs the script of a method, if there is one, and then fails with Err.
func (c FakeConverter) before(ctx context.Context, method string) error {
	if c.Script != nil {
		if err := c.Script.before(ctx, method); err != nil {
			return err
		}
	}
	return c.Err
}

// Sticker names the file and what its style adds: "png:<file>+thick+«Мяу»+plate".
func (c FakeConverter) Sticker(ctx context.Context, data []byte, style stickerbot.Style) ([]byte, error) {
	if err := c.before(ctx, "Sticker"); err != nil {
		return nil, err
	}
	out := "png:" + string(data)
	switch style.Outline {
	case stickerbot.OutlineThin:
		out += "+thin"
	case stickerbot.OutlineThick:
		out += "+thick"
	}
	if style.Text != "" {
		out += "+«" + style.Text + "»"
	}
	if style.Lettering == stickerbot.LetteringPlate {
		out += "+plate"
	}
	return []byte(out), nil
}

// Flatten names the background before the sticker.
func (c FakeConverter) Flatten(_ context.Context, sticker []byte, style stickerbot.Style) (stickerbot.Preview, error) {
	if c.Err != nil {
		return stickerbot.Preview{}, c.Err
	}
	back := "white:"
	if style.Tinted() {
		back = "tinted:"
	}
	return stickerbot.Preview{PNG: append([]byte(back), sticker...), Transparent: c.Transparent, CutOut: c.CutOut}, nil
}

// MissingGlyphs has a font of ASCII and the Russian alphabet only.
func (c FakeConverter) MissingGlyphs(text string) ([]rune, error) {
	var missing []rune
	for _, r := range text {
		drawn := (r >= ' ' && r <= '~') || (r >= 'А' && r <= 'я') || r == 'Ё' || r == 'ё'
		if !drawn && !slices.Contains(missing, r) {
			missing = append(missing, r)
		}
	}
	return missing, c.Err
}

func (c FakeConverter) Size(context.Context, []byte) (int, int, error) {
	return c.W, c.H, c.Err
}

func (c FakeConverter) Tiles(ctx context.Context, _ []byte, g stickerbot.Grid) ([][]byte, error) {
	if err := c.before(ctx, "Tiles"); err != nil {
		return nil, err
	}
	out := make([][]byte, g.Tiles())
	for i := range out {
		out[i] = fmt.Appendf(nil, "tile-%d", i)
	}
	return out, nil
}

// TilesPreview names the grid and the file it was asked for.
func (c FakeConverter) TilesPreview(ctx context.Context, data []byte, g stickerbot.Grid) ([]byte, bool, error) {
	if err := c.before(ctx, "TilesPreview"); err != nil {
		return nil, false, err
	}
	return fmt.Appendf(nil, "mosaic:%dx%d:%s", g.Cols, g.Rows, data), c.Transparent, nil
}

// Cover returns an empty PNG of Telegram's size, which FakeSets accepts.
func (c FakeConverter) Cover(context.Context, []byte) ([]byte, error) {
	if c.Err != nil {
		return nil, c.Err
	}
	var buf bytes.Buffer
	err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, stickerbot.CoverSide, stickerbot.CoverSide)))
	return buf.Bytes(), err
}

// FakePayments records refunds. Like Telegram, it refunds a charge once and
// answers a repeated refund with ErrAlreadyRefunded. Its Script scripts the
// method "Refund".
type FakePayments struct {
	Script
	mu       sync.Mutex
	Refunded []string
}

var _ stickerbot.Payments = (*FakePayments)(nil)

func (p *FakePayments) Refund(ctx context.Context, _ int64, chargeID string) error {
	if err := p.before(ctx, "Refund"); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if slices.Contains(p.Refunded, chargeID) {
		return stickerbot.ErrAlreadyRefunded
	}
	p.Refunded = append(p.Refunded, chargeID)
	return p.after("Refund")
}

// FileConverter is a FakeConverter that lets a test act when a certain
// file becomes a sticker: FakeFiles gives a file its id as bytes. The zero value
// is ready.
type FileConverter struct {
	FakeConverter
	mu       sync.Mutex // guards the fields below; not held while a hook runs
	on       map[string]func() error
	rendered []string
}

// On runs act each time the file is rendered; an error fails the render.
func (c *FileConverter) On(file string, act func() error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.on == nil {
		c.on = map[string]func() error{}
	}
	c.on[file] = act
}

// Rendered lists the files in the order of their renders, failed ones included.
func (c *FileConverter) Rendered() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.rendered)
}

func (c *FileConverter) Sticker(ctx context.Context, data []byte, style stickerbot.Style) ([]byte, error) {
	file := string(data)
	c.mu.Lock()
	c.rendered = append(c.rendered, file)
	act := c.on[file]
	c.mu.Unlock()
	if act != nil {
		if err := act(); err != nil {
			return nil, err
		}
	}
	return c.FakeConverter.Sticker(ctx, data, style)
}
