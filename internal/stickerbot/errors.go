package stickerbot

import (
	"errors"
	"fmt"
	"time"
)

// Domain errors. The adapters translate their failures into these, and the
// Telegram adapter picks what to tell the user by them.
var (
	ErrNotFound         = errors.New("stickerbot: not found")
	ErrFileTooLarge     = errors.New("stickerbot: file too large to download")
	ErrUnsupportedImage = errors.New("stickerbot: not an image the bot can read")
	ErrImageTooLarge    = errors.New("stickerbot: image has too many pixels")
	ErrSetFull          = errors.New("stickerbot: sticker set is full")
	ErrSetGone          = errors.New("stickerbot: sticker set no longer exists")
	ErrNameTaken        = errors.New("stickerbot: sticker set name is taken")
	ErrBadEmoji         = errors.New("stickerbot: not an emoji")
	ErrStickerGone      = errors.New("stickerbot: sticker no longer exists")
	ErrBadTitle         = errors.New("stickerbot: bad pack title")
	ErrTextTooLong      = errors.New("stickerbot: sticker text is too long")
	ErrTextDoesNotFit   = errors.New("stickerbot: sticker text does not fit the picture at a readable size")
	ErrSameTitle        = errors.New("stickerbot: pack already has this title")
	ErrBadGrid          = errors.New("stickerbot: mosaic grid out of bounds")
	ErrMosaicLimit      = errors.New("stickerbot: no mosaics left")
	ErrBadOrder         = errors.New("stickerbot: payment does not match the offer")
	ErrNotOnSale        = errors.New("stickerbot: product is not on sale")
	ErrAlreadyRefunded  = errors.New("stickerbot: payment already refunded")
	// ErrChargeUnrecorded and ErrOpenCase refuse another purchase: an earlier
	// charge of the payer has no record yet, or it waits for support.
	ErrChargeUnrecorded = errors.New("stickerbot: an earlier charge is not recorded yet")
	ErrOpenCase         = errors.New("stickerbot: an earlier charge waits for support")
	// ErrRejected means Telegram answered a sticker call with a refusal the
	// bot has no closer error for: nothing changed in Telegram.
	ErrRejected = errors.New("stickerbot: Telegram refused the request")
	// ErrUnconfirmed means Telegram may or may not have added a sticker and
	// reading the set back did not confirm it: adding again could make it twice.
	ErrUnconfirmed = errors.New("stickerbot: outcome of adding a sticker is unknown")
	// ErrDeleteUnconfirmed means Telegram may or may not have deleted one of
	// several same stickers: deleting again could take a second one.
	ErrDeleteUnconfirmed = errors.New("stickerbot: outcome of deleting one of the same stickers is unknown")
	// ErrSetUnconfirmed means a new set may or may not exist, or may or may
	// not be stored as a pack, and the bot could not confirm which: it is
	// neither adopted nor deleted, a person settles it. A mosaic's is
	// ErrMosaicPending: the bot settles that itself.
	ErrSetUnconfirmed = errors.New("stickerbot: outcome of creating a sticker set is unknown")
	// ErrOrphanSet means Telegram created a set the database did not store
	// and deleting it failed: the set is left without a pack.
	ErrOrphanSet = errors.New("stickerbot: sticker set left without a pack")
	// ErrTermsChanged means a mosaic would take something dearer than the user was
	// told: a free one instead of nothing, or a purchase. Nothing is reserved.
	ErrTermsChanged = errors.New("stickerbot: a mosaic would take more than was shown")
	// ErrLossesChanged means deleting the data would take something else than the
	// user was told: nothing is deleted.
	ErrLossesChanged = errors.New("stickerbot: what a deletion takes has changed")
	// ErrMosaicPending means a mosaic's set may exist without a stored pack. What
	// it takes stays reserved and the set is kept: RecoverMosaic settles both,
	// unless the pack was stored after all and only the answer was lost.
	ErrMosaicPending = errors.New("stickerbot: outcome of making a mosaic is unknown")
	// ErrUseGone means there is no unsettled attempt to commit, or no user to
	// record one for: the user deleted their data or it was settled before.
	ErrUseGone = errors.New("stickerbot: mosaic attempt is settled or gone")
	// ErrStickerCopies means the set has the same sticker several times, so the
	// one to undo cannot be told: nothing was deleted.
	ErrStickerCopies = errors.New("stickerbot: several copies of the sticker in the set")
	// ErrTitleRejected means Telegram refused a pack's new title: the old one stays.
	ErrTitleRejected = errors.New("stickerbot: Telegram refused the title")
	// ErrCoverKind means the pack's kind takes its cover another way.
	ErrCoverKind = errors.New("stickerbot: cover does not suit the pack's kind")
	// ErrSetChanged means a mosaic's set no longer matches its grid: its emoji
	// cannot be told by row and column.
	ErrSetChanged = errors.New("stickerbot: mosaic set was changed")
	// ErrCoverRejected means Telegram refused a cover: the old one stays.
	ErrCoverRejected = errors.New("stickerbot: Telegram refused the cover")
	// ErrCoverUnconfirmed means Telegram may or may not have changed a cover.
	// The Bot API gives nothing to compare it with, and repeating is safe.
	ErrCoverUnconfirmed = errors.New("stickerbot: outcome of changing a cover is unknown")
	// Why AddBatch ended before the last image, besides the errors of AddSticker.
	ErrBatchStopped = errors.New("stickerbot: batch stopped by the user")
	ErrBatchTime    = errors.New("stickerbot: no time left to start another image")
	ErrBatchQueue   = errors.New("stickerbot: too many batches of the user wait already")
	ErrBatchBroken  = errors.New("stickerbot: batch given up after a failure")
	// ErrFeedbackNotFound means no request of a user of the bot sits under
	// that message of the support chat.
	ErrFeedbackNotFound = errors.New("stickerbot: feedback message not found")
)

// RateLimitedError means Telegram asked to wait before the next sticker call.
type RateLimitedError struct {
	RetryAfter time.Duration
}

func (e *RateLimitedError) Error() string {
	return fmt.Sprintf("stickerbot: rate limited, retry after %s", e.RetryAfter)
}

// MissingGlyphsError means the bot's font lacks some characters of a sticker's
// text. Its message does not name them: errors get logged, and they are the
// user's text.
type MissingGlyphsError struct {
	Runes []rune // each once, in the order of the text
}

func (e *MissingGlyphsError) Error() string {
	return "stickerbot: the font cannot draw some characters of the sticker text"
}

// definitive reports a Telegram answer that refused a sticker call: nothing
// changed in Telegram. Any other error (a timeout, a 5xx, a dropped
// connection, an expired request) leaves the outcome unknown: the request may
// still land in Telegram later.
func definitive(err error) bool {
	var rl *RateLimitedError
	return errors.As(err, &rl) || errors.Is(err, ErrRejected) ||
		errors.Is(err, ErrSetFull) || errors.Is(err, ErrSetGone) || errors.Is(err, ErrNameTaken) ||
		errors.Is(err, ErrBadEmoji) || errors.Is(err, ErrStickerGone) || errors.Is(err, ErrUnsupportedImage) ||
		errors.Is(err, ErrFileTooLarge) || errors.Is(err, ErrImageTooLarge)
}
