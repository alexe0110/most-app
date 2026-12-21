package telegram

import (
	"time"

	"github.com/alexe0110/most-app/internal/platform/tg"
)

// Lifetimes of the in-memory state. A restart empties it: a button of a lost
// draft answers textDraftGone and the user sends the picture again; a lost title
// wait makes the title an ordinary message; a button of a lost payment pick
// answers textPayStale and the user sends /paysupport again.
const (
	draftTTL   = 30 * time.Minute
	titleTTL   = 10 * time.Minute
	receiptTTL = 10 * time.Minute
)

// draft is a file waiting for the user's choice: an image (emoji or mosaic), a
// foreign sticker (add to my pack) or a sticker of the user's pack (delete).
// It holds file ids only, never the file.
type draft struct {
	owner   int64  // Telegram id of the user who may press its buttons
	fileID  string // the image or the sticker
	image   bool   // an image: the mosaic is offered
	emoji   string // a foreign sticker's own emoji
	setName string // the user's set the sticker is in, for delete
	chat    int64  // where the result goes
	msg     int    // the message the result replaces; 0 sends a new one
}

// prompt is a message that shows a draft's buttons.
type prompt struct {
	tok  string
	chat int64
	msg  int
}

// receiptPick is the payments /paysupport offered one user, by the index of
// their buttons: the buttons carry an index, never a charge id.
type receiptPick struct {
	owner   int64    // Telegram id of the user who may press its buttons
	charges []string // charge ids, newest first
}

// stores is the adapter's memory. last points each user at the prompt of their
// newest image, so an emoji typed as text applies to it.
type stores struct {
	drafts   *tg.TTLMap[string, draft]
	last     *tg.TTLMap[int64, prompt]
	titles   *tg.TTLMap[int64, struct{}]
	receipts *tg.TTLMap[string, receiptPick]
}

func newStores() *stores {
	return &stores{
		drafts:   tg.NewTTLMap[string, draft](draftTTL, tg.MaxStoreEntries, time.Now),
		last:     tg.NewTTLMap[int64, prompt](draftTTL, tg.MaxStoreEntries, time.Now),
		titles:   tg.NewTTLMap[int64, struct{}](titleTTL, tg.MaxStoreEntries, time.Now),
		receipts: tg.NewTTLMap[string, receiptPick](receiptTTL, tg.MaxStoreEntries, time.Now),
	}
}

// forget drops everything held for the user: drafts, the newest prompt, a
// title wait and payment picks.
func (s *stores) forget(user int64) {
	s.drafts.DeleteFunc(func(_ string, d draft) bool { return d.owner == user })
	s.last.Delete(user)
	s.titles.Delete(user)
	s.dropPicks(user)
}

// dropPicks forgets the payment picks offered to the user.
func (s *stores) dropPicks(user int64) {
	s.receipts.DeleteFunc(func(_ string, p receiptPick) bool { return p.owner == user })
}

// put stores a draft under a new token.
func (s *stores) put(d draft) string {
	tok := tg.NewToken()
	s.drafts.Set(tok, d)
	return tok
}

// prompted records the message showing an image draft's buttons. A draft
// already taken by a quick tap is left alone.
func (s *stores) prompted(tok string, d draft, chat int64, msg int) {
	if _, ok := s.drafts.Get(tok); ok && d.image {
		s.last.Set(d.owner, prompt{tok: tok, chat: chat, msg: msg})
	}
}

// take removes the user's draft, so a double tap acts once. Another user's tap
// leaves it in place.
func (s *stores) take(tok string, user int64) (draft, bool) {
	d, ok := s.drafts.TakeIf(tok, func(d draft) bool { return d.owner == user })
	if ok {
		s.last.DeleteFunc(func(u int64, p prompt) bool { return u == user && p.tok == tok })
	}
	return d, ok
}

// peek returns the user's draft and keeps it.
func (s *stores) peek(tok string, user int64) (draft, bool) {
	d, ok := s.drafts.Get(tok)
	return d, ok && d.owner == user
}

// putBack restores a draft taken for an attempt that failed in a way worth
// retrying, so its buttons work again.
func (s *stores) putBack(tok string, d draft) {
	s.drafts.Set(tok, d)
	s.prompted(tok, d, d.chat, d.msg)
}
