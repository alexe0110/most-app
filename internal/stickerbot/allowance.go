package stickerbot

import (
	"slices"
	"time"
)

// UseSource is what pays for a mosaic.
type UseSource string

// Sources of a mosaic, in the order they are spent.
const (
	UsePro  UseSource = "pro"  // Pro was active when the mosaic was reserved
	UseFree UseSource = "free" // one of FreeMosaics
	UsePaid UseSource = "paid" // a unit of a purchase
)

// UseID identifies one attempt to make a mosaic; the service makes it.
type UseID string

// cost orders the sources by what they cost the user; an empty one, of a screen
// that offered no mosaic, costs less than any.
func (s UseSource) cost() int { return slices.Index([]UseSource{UsePro, UseFree, UsePaid}, s) }

// Lot is an unrefunded purchase of mosaics with some of them left.
type Lot struct {
	ChargeID string
	Left     int
}

// Allowance is what the user can make mosaics with at a moment. An attempt
// whose outcome is unknown holds what it took, so nothing is spent twice.
type Allowance struct {
	ProUntil time.Time
	FreeUsed int   // free mosaics made or being made within FreeWindow
	Lots     []Lot // oldest first
	Pending  int   // attempts whose outcome is unknown yet
}

// Choose picks what the next mosaic takes at now: Pro, then a free one, then
// the oldest purchase, whose charge id it returns. shown is what the user was
// told it would take: nothing dearer is taken instead (ErrTermsChanged), in the
// order Pro, a free one, a purchase; something cheaper is. ErrMosaicLimit if there
// is nothing to take. Every Repo calls it under the user's lock.
func (a Allowance) Choose(now time.Time, shown UseSource) (source UseSource, chargeID string, err error) {
	switch {
	case a.pro(now):
		source = UsePro
	case a.freeLeft(now) > 0:
		source = UseFree
	case len(a.Lots) > 0:
		source, chargeID = UsePaid, a.Lots[0].ChargeID
	default:
		return "", "", ErrMosaicLimit
	}
	if source.cost() > shown.cost() {
		return "", "", ErrTermsChanged
	}
	return source, chargeID, nil
}

// next is what the next mosaic takes once the user is told so; empty if there is
// nothing left.
func (a Allowance) next(now time.Time) UseSource {
	source, _, err := a.Choose(now, UsePaid)
	if err != nil {
		return "" // ErrMosaicLimit: nothing is dearer than a purchase
	}
	return source
}

func (a Allowance) pro(now time.Time) bool { return Settings{ProUntil: a.ProUntil}.Pro(now) }

// freeLeft is how many free mosaics remain, -1 with Pro.
func (a Allowance) freeLeft(now time.Time) int {
	if a.pro(now) {
		return -1
	}
	return max(0, FreeMosaics-a.FreeUsed)
}

// paidLeft is how many mosaics remain of all the purchases.
func (a Allowance) paidLeft() int {
	n := 0
	for _, l := range a.Lots {
		n += l.Left
	}
	return n
}

// NewUse is an attempt to make a mosaic, recorded before Telegram is asked for
// its set.
type NewUse struct {
	ID    UseID
	User  UserID
	Shown UseSource // what the user was told the mosaic would take
	Set   string    // the name the set will have: the attempt is settled by it
	Title string
	Grid  Grid
	At    time.Time
}

// StaleUse is an attempt whose outcome nobody settled in time.
type StaleUse struct {
	ID   UseID
	User User
	Set  string
	Grid Grid
	At   time.Time // when it was made: with ID, its place in the list
}
