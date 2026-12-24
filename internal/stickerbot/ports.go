package stickerbot

import (
	"context"
	"slices"
	"time"
)

// Repo stores packs, settings and payments.
type Repo interface {
	// Ready answers whether the database takes queries now.
	Ready(ctx context.Context) error
	// CurrentPack is the sticker pack new stickers go to; ErrNotFound if none.
	CurrentPack(ctx context.Context, user UserID) (Pack, error)
	// Packs lists the user's live packs of a kind but the current one, newest
	// first (equal times by id): at most limit, after skipping offset.
	Packs(ctx context.Context, user UserID, kind Kind, limit, offset int) ([]Pack, error)
	// CountPacks counts the packs that Packs lists.
	CountPacks(ctx context.Context, user UserID, kind Kind) (int, error)
	Pack(ctx context.Context, user UserID, id PackID) (Pack, error)
	PackByName(ctx context.Context, user UserID, name string) (Pack, error)
	// CreatePack stores a pack. A sticker pack replaces the current one and
	// clears the pending title, the pack in Replaces is forgotten and the
	// attempt in Use is committed, in one transaction. ErrUseGone, with nothing
	// stored, if there is no such unsettled attempt.
	CreatePack(ctx context.Context, p NewPack) (Pack, error)
	SetPackCount(ctx context.Context, user UserID, id PackID, count int) error
	// SetPackTitle stores the title of a live pack; ErrNotFound if there is no
	// such pack.
	SetPackTitle(ctx context.Context, user UserID, id PackID, title string) error
	// OtherStickerTitles lists the distinct titles of the user's sticker packs
	// but id, deleted ones included.
	OtherStickerTitles(ctx context.Context, user UserID, id PackID) ([]string, error)
	// SetCurrentPack makes a live sticker pack current and clears the pending
	// title, in one transaction; ErrNotFound if there is no such pack.
	SetCurrentPack(ctx context.Context, user UserID, id PackID) error
	DeletePack(ctx context.Context, user UserID, id PackID) error
	// Allowance is what the user can make mosaics with at the given time.
	Allowance(ctx context.Context, user UserID, at time.Time) (Allowance, error)
	// ReserveUse decides what a mosaic takes (Allowance.Choose) and records the
	// attempt with it, in one transaction under the user's lock: two attempts
	// never take the same unit. ErrMosaicLimit, ErrTermsChanged and ErrNotFound,
	// if the user is gone, record nothing.
	ReserveUse(ctx context.Context, u NewUse) error
	// ReleaseUse gives back what an unsettled attempt took. false: it was
	// settled before or never recorded, and nothing changed.
	ReleaseUse(ctx context.Context, id UseID) (bool, error)
	// StaleUses lists the unsettled attempts of all users made before t, oldest
	// first (equal times by id): at most limit of those that come after the
	// given one; the zero StaleUse begins.
	StaleUses(ctx context.Context, t time.Time, after StaleUse, limit int) ([]StaleUse, error)
	// RecordEvent stores a product event.
	RecordEvent(ctx context.Context, e Event) error
	// DeleteEventsBefore deletes the product events of all users made before t.
	DeleteEventsBefore(ctx context.Context, t time.Time) error
	Settings(ctx context.Context, user UserID) (Settings, error)
	// SetNextTitle stores the title of the next new pack; "" clears it.
	SetNextTitle(ctx context.Context, user UserID, title string) error
	// AddPayment records a charge once and, when period > 0 and the charge is
	// linked to a user, extends their Pro by period from the later of at and
	// its current end and stores that interval as the charge's grant, in one
	// transaction. A charge with Units needs no more: its record is what the
	// user spends mosaics from. A charge recorded before changes nothing: Added
	// is false, Payment is the recorded one, ProUntil is its user's only if it
	// has a grant; ErrAlreadyRefunded if it was refunded, a refund marker
	// included.
	AddPayment(ctx context.Context, p Payment, period time.Duration, at time.Time) (Settlement, error)
	// Payment finds a payment by its Telegram charge id; ErrNotFound if none.
	Payment(ctx context.Context, chargeID string) (Payment, error)
	// Payments returns existing records for the given charge IDs.
	Payments(ctx context.Context, chargeIDs []string) ([]Payment, error)
	// RefundPayment records a confirmed refund at at, once. An absent charge
	// gets a marker that blocks a late payment. A recorded one loses the
	// unused rest of its grant (Retract), and the payer's later grants and Pro
	// end move back by as much, in one transaction; mosaics it bought and not
	// reserved yet are gone with it. ErrAlreadyRefunded if it was refunded
	// before, with the refund as recorded and its mosaics as they stand now.
	RefundPayment(ctx context.Context, chargeID string, payer int64, at time.Time) (Refund, error)
	// OpenPaymentCases counts the charges that wait for support: recorded
	// with an issue and not refunded.
	OpenPaymentCases(ctx context.Context) (int, error)
	// HasOpenPaymentCase reports whether one of them was paid from this Telegram
	// account, linked to a profile or not: a payer without one has cases too.
	HasOpenPaymentCase(ctx context.Context, tgUserID int64) (bool, error)
	// Receipts lists the user's own payments, newest first, at most limit.
	// Own means linked to the user, never matched by Telegram id: the
	// payments of a deleted profile never show to a later one.
	Receipts(ctx context.Context, user UserID, limit int) ([]Receipt, error)
	// Receipt finds one of the user's own payments by its charge id;
	// ErrNotFound if the charge is not linked to them.
	Receipt(ctx context.Context, user UserID, chargeID string) (Receipt, error)
	// DeleteUserData deletes the user with their packs, settings, attempts to
	// make mosaics and events and unlinks their payments, atomically. A later
	// update creates the user afresh.
	DeleteUserData(ctx context.Context, user UserID) error
}

// Feedback keeps the links between the messages of the support chat and the
// users who wrote them; the text and files stay in Telegram.
type Feedback interface {
	// RecordFeedback stores the messages of one request and deletes the links,
	// anyone's, created before expired, in one transaction: new requests carry
	// the retention.
	RecordFeedback(ctx context.Context, r FeedbackRecord, expired time.Time) error
	// CountFeedbackSince counts the user's requests (not messages) made since the given time.
	CountFeedbackSince(ctx context.Context, user UserID, since time.Time) (int, error)
	// FeedbackAuthor returns the Telegram id of the user behind a message of the
	// support chat; ErrFeedbackNotFound if it is unknown or the user deleted
	// their data. It only reads.
	FeedbackAuthor(ctx context.Context, chatID int64, msgID int) (tgUserID int64, err error)
}

// Files downloads a Telegram file by id; ErrFileTooLarge above the Bot API limit.
type Files interface {
	Download(ctx context.Context, fileID string) ([]byte, error)
}

// Converter turns images into what Telegram accepts. It is CPU-heavy and bounds
// its own concurrency.
type Converter interface {
	// Sticker makes a static sticker: PNG, the longer side 512 px, at most 512 KB,
	// decorated with style. A picture without a cut-out edge gets no outline;
	// ErrTextDoesNotFit if the letters of the text would be too small to read.
	Sticker(ctx context.Context, data []byte, style Style) ([]byte, error)
	// Flatten puts a sticker made by Sticker with the same style on the
	// background of its preview.
	Flatten(ctx context.Context, sticker []byte, style Style) (Preview, error)
	// MissingGlyphs lists the characters of a sticker's text that Sticker cannot
	// draw, each once, in order.
	MissingGlyphs(text string) ([]rune, error)
	// Size reads the image's dimensions without decoding it.
	Size(ctx context.Context, data []byte) (width, height int, err error)
	// Tiles crops the image to the grid's proportions and cuts it into
	// 100×100 PNG tiles, row by row.
	Tiles(ctx context.Context, data []byte, g Grid) ([][]byte, error)
	// TilesPreview draws the same tiles as one PNG, to show before they are
	// made: the crop of Tiles, on white, with lines between the tiles. It reports
	// whether the tiles have transparent pixels.
	TilesPreview(ctx context.Context, data []byte, g Grid) (png []byte, transparent bool, err error)
	// Cover makes a sticker set's cover: the whole picture in the middle of a
	// transparent PNG of CoverSide pixels a side, at most MaxCoverBytes.
	Cover(ctx context.Context, data []byte) ([]byte, error)
}

// Sets is Telegram's sticker set API.
type Sets interface {
	// Upload stores a static sticker file for later use in a set and returns its file id.
	Upload(ctx context.Context, user int64, png []byte) (fileID string, err error)
	// Create makes a set; ErrNameTaken if the name is in use. Its domain
	// errors, ErrRejected and *RateLimitedError are Telegram's refusals; any
	// other error may come before or after Telegram created the set.
	Create(ctx context.Context, s NewSet) error
	// Add appends a sticker; ErrSetFull, ErrSetGone, ErrBadEmoji, ErrRejected.
	// Any other error, but a rate limit, may come after Telegram added it.
	Add(ctx context.Context, user int64, name string, st InputSticker) error
	// Get reads a set; ErrSetGone if it no longer exists.
	Get(ctx context.Context, name string) (Set, error)
	// DeleteSticker removes a sticker from its set by the file id of a fresh
	// Get; ErrStickerGone if it is not there. Any error that is not a refusal
	// may come after Telegram removed it.
	DeleteSticker(ctx context.Context, fileID string) error
	// DeleteSet deletes a set; ErrSetGone if it no longer exists.
	DeleteSet(ctx context.Context, name string) error
	// SetTitle renames a set; ErrSetGone if it no longer exists. Repeating it
	// is safe.
	SetTitle(ctx context.Context, name, title string) error
	// SetStickerCover makes a PNG from Converter.Cover the cover of a sticker
	// pack; nil resets it to the first sticker. Its domain errors, ErrRejected
	// and *RateLimitedError are refusals; any other error may come after
	// Telegram changed the cover. Repeating it is safe.
	SetStickerCover(ctx context.Context, user int64, name string, png []byte) error
	// SetEmojiCover is SetStickerCover for a custom-emoji set: the cover is one
	// of the set's own emoji; "" resets it.
	SetEmojiCover(ctx context.Context, name, emojiID string) error
}

// Payments is Telegram's Stars API.
type Payments interface {
	// Refund returns a Stars payment; ErrAlreadyRefunded if Telegram did it before.
	Refund(ctx context.Context, user int64, chargeID string) error
}

// NewSet is a sticker set to create.
type NewSet struct {
	User     int64
	Kind     Kind
	Name     string
	Title    string
	Stickers []InputSticker
}

// InputSticker is one sticker for a set: an uploaded file id or the PNG itself.
type InputSticker struct {
	FileID string
	PNG    []byte
	Emoji  []string
}

// Set is a sticker set as Telegram has it, stickers in order.
type Set struct {
	Title    string
	Kind     Kind
	Stickers []SetSticker
}

// Sticker finds a sticker of the set by its unique id; false if the set does
// not have it.
func (s Set) Sticker(uniqueID string) (SetSticker, bool) {
	i := slices.IndexFunc(s.Stickers, func(st SetSticker) bool { return st.UniqueID == uniqueID })
	if i < 0 || uniqueID == "" { // no id proves nothing
		return SetSticker{}, false
	}
	return s.Stickers[i], true
}

// copies counts the set's stickers with the unique id.
func (s Set) copies(uniqueID string) int {
	n := 0
	for _, st := range s.Stickers {
		if st.UniqueID == uniqueID {
			n++
		}
	}
	return n
}

// SetSticker is one sticker of a set.
type SetSticker struct {
	FileID        string // downloads the sticker; may differ from one read to another
	UniqueID      string // tells the sticker from others; cannot download it
	CustomEmojiID string
}
