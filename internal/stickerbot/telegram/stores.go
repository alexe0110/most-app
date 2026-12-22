package telegram

import (
	"context"
	"sync"
	"time"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// Lifetimes of the in-memory state. A restart empties it: a button of a lost
// draft answers textDraftGone and the user sends the picture again; a lost title
// wait makes the title an ordinary message; a button of a lost rename preview
// answers textActionGone and the user starts from the pack's card; a button of a
// lost payment pick answers textPayStale and the user sends /paysupport again.
const (
	draftTTL   = 30 * time.Minute
	titleTTL   = 10 * time.Minute
	receiptTTL = 10 * time.Minute
)

// draft is a file waiting for the user's choice: an image (emoji or mosaic), a
// foreign sticker (add to my pack) or a sticker of the user's pack (delete,
// make it the cover).
// It holds file ids only, never the file.
type draft struct {
	owner    int64  // Telegram id of the user who may press its buttons
	fileID   string // the image or the sticker
	uniqueID string // the sticker's stable id, to find it in its set
	image    bool   // an image: the mosaic is offered
	emoji    string // the foreign sticker or the failed image attempt’s emoji
	setName  string // the user's set the sticker is in, for delete and cover
	cover    bool   // the sticker may become the cover of setName
	chat     int64  // where the result goes
	revision uint64 // invalidates an in-flight grid offer when the choice changes
	msg      int    // the message the result replaces; 0 sends a new one
}

// prompt is a message that shows a draft's buttons.
type prompt struct {
	tok  string
	chat int64
	msg  int
}

// titleWait is the title the user is typing: for the next new pack or, if
// rename names a pack, for that one. Only the former has to do with the pending
// title in the database.
type titleWait struct {
	tok    string // of the prompt's cancel button
	prompt string // asked again when the user sends emoji instead
	rename packButton
	title  string // of the pack to rename, as the prompt shows it
}

// renameDraft is the new title shown to the user, until they save or cancel it.
type renameDraft struct {
	tok  string
	want stickerbot.Rename
	from listPage // where the pack's card leads back to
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
	used     *tg.TTLMap[string, int64]
	mu       sync.Mutex
	locks    map[int64]*dialogLock
	last     *tg.TTLMap[int64, prompt]
	titles   *tg.TTLMap[int64, titleWait]
	renames  *tg.TTLMap[int64, renameDraft] // one per user, the newest
	receipts *tg.TTLMap[string, receiptPick]
}

func newStores() *stores {
	return &stores{
		drafts:   tg.NewTTLMap[string, draft](draftTTL, tg.MaxStoreEntries, time.Now),
		used:     tg.NewTTLMap[string, int64](draftTTL, tg.MaxStoreEntries, time.Now),
		locks:    make(map[int64]*dialogLock),
		last:     tg.NewTTLMap[int64, prompt](draftTTL, tg.MaxStoreEntries, time.Now),
		titles:   tg.NewTTLMap[int64, titleWait](titleTTL, tg.MaxStoreEntries, time.Now),
		renames:  tg.NewTTLMap[int64, renameDraft](draftTTL, tg.MaxStoreEntries, time.Now),
		receipts: tg.NewTTLMap[string, receiptPick](receiptTTL, tg.MaxStoreEntries, time.Now),
	}
}

// The dialogue lock orders state changes and their UI updates for one owner.
// Slow image reads and mutations run outside it, with their token checked
// when they return. Entries exist only for active handlers.
type dialogLock struct {
	ch   chan struct{}
	refs int
}

func (s *stores) lock(ctx context.Context, user int64) (func(), bool) {
	if ctx.Err() != nil {
		return nil, false
	}
	s.mu.Lock()
	l := s.locks[user]
	if l == nil {
		l = &dialogLock{ch: make(chan struct{}, 1)}
		s.locks[user] = l
	}
	l.refs++
	s.mu.Unlock()
	select {
	case l.ch <- struct{}{}:
		unlock := func() {
			<-l.ch
			s.release(user, l)
		}
		if ctx.Err() != nil {
			unlock()
			return nil, false
		}
		return unlock, true
	case <-ctx.Done():
		s.release(user, l)
		return nil, false
	}
}

func (s *stores) release(user int64, l *dialogLock) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l.refs--
	if l.refs == 0 {
		delete(s.locks, user)
	}
}

// forget drops everything held for the user: drafts, the newest prompt, a
// title wait, a rename preview and payment picks.
func (s *stores) forget(user int64) {
	s.drafts.DeleteFunc(func(_ string, d draft) bool { return d.owner == user })
	s.used.DeleteFunc(func(_ string, owner int64) bool { return owner == user })
	s.last.Delete(user)
	s.titles.Delete(user)
	s.renames.Delete(user)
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

// askTitle starts a fresh title request. Older prompts cannot cancel it.
func (s *stores) askTitle(user int64, w titleWait) string {
	w.tok = tg.NewToken()
	s.titles.Set(user, w)
	return w.tok
}

// putRename keeps a previewed rename under a new token; it replaces the
// user's earlier one.
func (s *stores) putRename(user int64, want stickerbot.Rename, from listPage) string {
	tok := tg.NewToken()
	s.renames.Set(user, renameDraft{tok: tok, want: want, from: from})
	return tok
}

// takeRename removes the user's rename preview, so a double tap saves once.
func (s *stores) takeRename(tok string, user int64) (renameDraft, bool) {
	d, ok := s.renames.TakeIf(user, func(d renameDraft) bool { return d.tok == tok })
	if ok {
		s.used.Set(tok, user)
	}
	return d, ok
}

// canRestoreRename reports whether a rename taken by tok may be offered again:
// not after the user previewed another one or deleted their data.
func (s *stores) canRestoreRename(tok string, user int64) bool {
	_, used := s.used.Take(tok)
	_, newer := s.renames.Get(user)
	return used && !newer
}

// canAskTitle reports whether the bot may ask for a title by itself: not over a
// newer title request or image.
func (s *stores) canAskTitle(user int64) bool {
	_, asked := s.titles.Get(user)
	_, image := s.last.Get(user)
	return !asked && !image
}

// discardImage ends the active image choice, including a choice whose
// mutation already started. Its own result can still finish.
func (s *stores) discardImage(user int64) {
	if p, ok := s.last.Take(user); ok {
		s.drafts.Delete(p.tok)
		s.used.Set(p.tok, user)
	}
}

func (s *stores) beginImage(d draft) string {
	s.discardImage(d.owner)
	s.titles.Delete(d.owner)
	tok := tg.NewToken()
	s.last.Set(d.owner, prompt{tok: tok, chat: d.chat})
	return tok
}

func (s *stores) latest(tok string, user int64) bool {
	p, ok := s.last.Get(user)
	return ok && p.tok == tok
}

// prompted records the current destination before new buttons can be used.
func (s *stores) prompted(tok string, d draft) {
	s.drafts.Set(tok, d)
	if d.image {
		s.last.Set(d.owner, prompt{tok: tok, chat: d.chat, msg: d.msg})
	}
}

// take removes the user's draft, so a double tap acts once. The latest
// image token remains to decide whether its failure can restore a prompt.
func (s *stores) take(tok string, user int64, allow func(draft) bool) (draft, bool) {
	d, ok := s.drafts.TakeIf(tok, func(d draft) bool {
		return d.owner == user && allow(d) && (!d.image || s.latest(tok, user))
	})
	if ok {
		s.used.Set(tok, user)
		d.revision++
	}
	return d, ok
}

func (s *stores) takeImage(tok string, user int64) (draft, bool) {
	return s.take(tok, user, func(d draft) bool { return d.image })
}

// peek returns the user's draft and keeps it.
func (s *stores) peek(tok string, user int64) (draft, bool) {
	d, ok := s.drafts.Get(tok)
	return d, ok && d.owner == user && (!d.image || s.latest(tok, user))
}

// putBack restores only a still-current image choice. Foreign sticker
// actions remain independent of the active image.
func (s *stores) putBack(tok string, d draft) {
	s.used.Delete(tok)
	s.prompted(tok, d)
}
