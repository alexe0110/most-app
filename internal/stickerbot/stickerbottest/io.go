package stickerbottest

import (
	"context"
	"fmt"
	"sync"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

// FakeFiles downloads a file as its own id; Err fails every download.
type FakeFiles struct {
	Err error
}

var _ stickerbot.Files = FakeFiles{}

func (f FakeFiles) Download(_ context.Context, fileID string) ([]byte, error) {
	if f.Err != nil {
		return nil, f.Err
	}
	return []byte(fileID), nil
}

// FakeConverter "converts" any image of W×H pixels; Err fails every call.
type FakeConverter struct {
	W, H int
	Err  error
}

var _ stickerbot.Converter = FakeConverter{}

func (c FakeConverter) Sticker(_ context.Context, data []byte) ([]byte, error) {
	if c.Err != nil {
		return nil, c.Err
	}
	return append([]byte("png:"), data...), nil
}

func (c FakeConverter) Size(context.Context, []byte) (int, int, error) {
	return c.W, c.H, c.Err
}

func (c FakeConverter) Tiles(_ context.Context, _ []byte, g stickerbot.Grid) ([][]byte, error) {
	if c.Err != nil {
		return nil, c.Err
	}
	out := make([][]byte, g.Tiles())
	for i := range out {
		out[i] = fmt.Appendf(nil, "tile-%d", i)
	}
	return out, nil
}

// FakePayments records refunds; Err fails them.
type FakePayments struct {
	mu       sync.Mutex
	Refunded []string
	Err      error
}

var _ stickerbot.Payments = (*FakePayments)(nil)

func (p *FakePayments) Refund(_ context.Context, _ int64, chargeID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.Err != nil {
		return p.Err
	}
	p.Refunded = append(p.Refunded, chargeID)
	return nil
}
