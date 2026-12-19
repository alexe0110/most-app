package convert

import (
	"bytes"
	"errors"
)

// MaxOutputBytes is Telegram's upload limit for a document.
const MaxOutputBytes = 50 << 20

// ErrOutputTooLarge means the generated result exceeds the upload limit.
var ErrOutputTooLarge = errors.New("convert: result exceeds output limit")

// outputBuffer limits document writers that can expand a compressed input.
type outputBuffer struct {
	buf bytes.Buffer
}

func (b *outputBuffer) Write(p []byte) (int, error) {
	if len(p) > MaxOutputBytes-b.buf.Len() {
		return 0, ErrOutputTooLarge
	}
	return b.buf.Write(p)
}

func (b *outputBuffer) Bytes() []byte { return b.buf.Bytes() }
