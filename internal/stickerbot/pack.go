package stickerbot

import "time"

// UserID is the bot's internal id of a user (stickers.users.id); the id shared
// across the series is the Telegram one.
type UserID string

// User is who a use case acts for: the internal id for the database and the
// Telegram id that owns the sticker sets.
type User struct {
	ID   UserID
	TgID int64
}

// PackID identifies a pack row (stickers.packs.id).
type PackID string

// Kind is what a pack holds.
type Kind string

// Pack kinds: a regular sticker pack and a custom-emoji set made from one picture.
const (
	KindStickers Kind = "stickers"
	KindMosaic   Kind = "mosaic"
)

// Telegram limits the product is built around (docs/products/most-stickers.md).
const (
	// MaxPackStickers is the size of a regular sticker set.
	MaxPackStickers = 120
	// MaxTitleLen is the longest sticker set title, in characters: Telegram counts
	// Unicode code points and cuts a longer title without an error.
	MaxTitleLen = 64
	// CoverSide is the side of a sticker pack's cover, in pixels.
	CoverSide = 100
	// MaxCoverBytes is the largest file of a sticker pack's cover.
	MaxCoverBytes = 128 * 1024
)

// PacksPerPage is how many packs a page of /packs lists besides the current one.
const PacksPerPage = 8

// Pack is a sticker set the bot created for the user. Count is the number of
// stickers as of the last change the bot made.
type Pack struct {
	ID        PackID
	User      UserID
	Kind      Kind
	Name      string // the set's short name, unique in Telegram
	Title     string
	Count     int
	Grid      Grid // mosaic only
	Current   bool
	CreatedAt time.Time
}

// TitleRoom is the part of a pack title that is the user's to choose.
type TitleRoom struct {
	Chars      int  // the most characters it can have
	Attributed bool // the free plan's @bot suffix follows it
}

// NewTitle is the exact title the user's next pack will get.
type NewTitle struct {
	Title string
	Room  TitleRoom // of Title
}

// PackPage is one page of the user's packs of one kind. The current sticker
// pack comes apart from the others, the same on every page.
type PackPage struct {
	Kind       Kind
	Number     int // from 1
	Prev, Next bool
	Current    *Pack  // nil if there is none; always nil for mosaics
	Packs      []Pack // newest first, without the current one
	OtherKind  bool   // the user has packs of the other kind
}

// Empty reports whether the user has no packs of the page's kind.
func (p PackPage) Empty() bool { return p.Current == nil && len(p.Packs) == 0 }

// Link is the t.me link that adds the set to the user's Telegram.
func (p Pack) Link() string {
	if p.Kind == KindMosaic {
		return "https://t.me/addemoji/" + p.Name
	}
	return "https://t.me/addstickers/" + p.Name
}

// NewPack is a pack to store after Telegram created its set. A sticker pack
// becomes the current one.
type NewPack struct {
	User  UserID
	Kind  Kind
	Name  string
	Title string
	Count int
	Grid  Grid
	// Replaces is the user's pack whose set is gone, "" if none: it is
	// forgotten with the new pack stored, so a failure keeps both as they were.
	Replaces PackID
	// Use is the attempt that made a mosaic, "" for a sticker pack: it is
	// committed with the pack stored.
	Use UseID
}

// Settings are the user's settings in the bot; the zero value is a user without
// Pro and without a pending title.
type Settings struct {
	ProUntil  time.Time
	NextTitle string
}

// Pro reports whether Pro is active at now.
func (s Settings) Pro(now time.Time) bool { return now.Before(s.ProUntil) }
