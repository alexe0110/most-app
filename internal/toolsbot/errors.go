package toolsbot

import "errors"

// Domain errors. The adapters translate their failures into these, and the
// Telegram adapter picks what to tell the user by them. A refusal of
// platform/admission passes as it is.
var (
	ErrNotAllowed     = errors.New("toolsbot: operation is not allowed")
	ErrBadInput       = errors.New("toolsbot: operation does not take these files")
	ErrFileTooLarge   = errors.New("toolsbot: files are too large to download")
	ErrDownload       = errors.New("toolsbot: download failed")
	ErrUnsupported    = errors.New("toolsbot: not an image the bot can read")
	ErrImageTooLarge  = errors.New("toolsbot: image has too many pixels")
	ErrResultTooLarge = errors.New("toolsbot: result is too large to send")
	// ErrNoGain means compressing cannot help: the image already fits the size,
	// or the result is not smaller than the source.
	ErrNoGain   = errors.New("toolsbot: compression gives no gain")
	ErrTimeout  = errors.New("toolsbot: operation took too long")
	ErrCanceled = errors.New("toolsbot: operation canceled")
	// ErrNotSent means Telegram refused the finished file: the chat has none.
	ErrNotSent = errors.New("toolsbot: Telegram refused the result")
	// ErrDeliveryUnknown means sending the finished file failed without an answer:
	// it may have arrived, so it must not be sent again unasked.
	ErrDeliveryUnknown = errors.New("toolsbot: outcome of sending the result is unknown")
)
