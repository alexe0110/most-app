package telegram

import (
	"context"
	"sync"
	"time"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// Lifetimes of the in-memory state. A restart empties it: a button of a lost
// draft answers toastDraftGone and the user sends the picture again; a lost title
// wait makes the title an ordinary message; a button of a lost rename preview
// answers textActionGone and the user starts from the pack's card; a button of a
// lost payment pick answers textPayStale and the user sends /paysupport again; a
// button of a lost album answers textAlbumGone, and an album lost while its parts
// were coming gets no answer at all.
const (
	draftTTL   = 30 * time.Minute
	titleTTL   = 10 * time.Minute
	receiptTTL = 10 * time.Minute
)

// draft is a file waiting for the user's choice: an image (emoji, its look, a mosaic
// and its grid, add or make after the preview), a foreign sticker (add to my pack)
// or a sticker of the user's pack (delete, make it the cover, undo its
// addition). It holds file ids and choices only, never the file. The text for a
// sticker is the user's own words: it is never logged.
type draft struct {
	owner       int64  // Telegram id of the user who may press its buttons
	fileID      string // the image or the sticker; unused by a delete, which reads a fresh one
	uniqueID    string // the sticker's stable id, to find it in its set
	image       bool   // an image: the mosaic is offered
	stage       stage  // of an image
	emoji       string // the foreign sticker's or the one chosen for the image
	setName     string // the user's set the sticker is in, for delete and cover
	cover       bool   // the sticker may become the cover of setName
	undo        bool   // the bot has just added the sticker: its button takes that back
	chat        int64  // where the result goes
	revision    uint64 // invalidates a preview in flight, and old buttons that add or make something, when the choice changes
	msg         int    // the message the result replaces; 0 sends a new one
	left        int    // the photo the draft moved off, until a new message stands in for it; msg is 0 meanwhile
	lowest      bool   // msg is a new message, below every question asked before it: prompted takes note
	photo       photoKind
	transparent bool // the sticker has transparent pixels, which the photo shows in the color of its background
	// The look of an image's sticker. A mosaic of the image has none of it.
	style  stickerbot.Style // the user's choice
	drawn  stickerbot.Style // of the last preview shown, so of the photo on msg if that is stickerPhoto
	cutOut bool             // the image as it is has an edge an outline can follow
	// The mosaic of an image: the grid shown or being drawn (zero: the service
	// picks it) and, after the first preview, the grids to choose from and the
	// image's size.
	grid          stickerbot.Grid
	grids         []stickerbot.Grid
	width, height int
	takes         stickerbot.UseSource // what its screen says the mosaic takes; empty: nothing left
	limitHit      bool                 // its screen has offered purchases once: the event is not repeated
}

// photoKind is the picture on a draft's message. With one the message's text is
// a caption, and it cannot become a text message.
type photoKind int

const (
	noPhoto photoKind = iota
	stickerPhoto
	mosaicPhoto // never above a screen about the sticker: see showSticker
	unsurePhoto // the last sticker's or the one before it: Telegram did not say
)

// stage is what an image waits for. It tells which buttons come back after a
// failure and what a newly chosen emoji does.
type stage int

const (
	stageEmoji        stage = iota // the user's choice of an emoji or a mosaic
	stageCaption                   // nothing: the emoji came in the caption, no preview
	stageRender                    // the preview being made
	stagePreview                   // the user's «Add»
	stageStyle                     // the choice of the sticker's look
	stageText                      // the text for the sticker, typed
	stageMosaicRender              // the mosaic's preview being made
	stageMosaic                    // the user's «Make the mosaic», or another grid
)

// rendering reports whether a preview is being made; its message is the
// render's own until it is done.
func (s stage) rendering() bool { return s == stageRender || s == stageMosaicRender }

// change starts another step of an image: whatever is in flight for the
// earlier one no longer counts. The message of a preview being made stays with
// that preview, which deletes it, so the next screen is a new message.
func (d *draft) change() {
	if d.stage.rendering() {
		d.stage, d.msg, d.photo = stageEmoji, 0, noPhoto
	}
	d.revision++
}

// picture is what the draft's sticker is made of.
func (d draft) picture() stickerbot.Picture {
	return stickerbot.Picture{FileID: d.fileID, Style: d.style}
}

// previewed reports whether the photo on the draft's message is the sticker as it
// would be added.
func (d draft) previewed() bool { return d.photo == stickerPhoto && d.drawn == d.style }

// leavePhoto moves the draft off its photo: the next screen is a new message.
func (d *draft) leavePhoto() { d.left, d.msg, d.photo = d.msg, 0, noPhoto }

// titleWait is the title the user is typing: for the next new pack or, if
// rename names a pack, for that one. Only the former has to do with the pending
// title in the database.
type titleWait struct {
	tok    string // of the prompt's cancel button
	prompt string // asked again when the user sends emoji instead
	rename packButton
	title  string               // of the pack to rename, as the prompt shows it
	room   stickerbot.TitleRoom // for the title, as the prompt tells it
}

// renameDraft is the new title shown to the user, until they save or cancel it.
type renameDraft struct {
	tok  string
	want stickerbot.Rename
	room stickerbot.TitleRoom // of the new title
	from listPage             // where the pack's card leads back to
}

// receiptPick is the payments /paysupport offered one user, by the index of
// their buttons: the buttons carry an index, never a charge id.
type receiptPick struct {
	owner   int64    // Telegram id of the user who may press its buttons
	charges []string // charge ids, newest first
}

// stores is the adapter's memory. last is the draft's token of each user's
// newest image, so an emoji typed as text applies to it.
type stores struct {
	drafts   *tg.TTLMap[string, draft]
	used     *tg.TTLMap[string, int64]
	mu       sync.Mutex // guards locks, and setChoice against endRender
	locks    map[int64]*dialogLock
	last     *tg.TTLMap[int64, string]
	titles   *tg.TTLMap[int64, titleWait]
	renames  *tg.TTLMap[int64, renameDraft] // one per user, the newest
	receipts *tg.TTLMap[string, receiptPick]
	// The albums, by group and by the token of their buttons (album_store.go).
	albums    *tg.TTLMap[albumKey, album]
	albumToks *tg.TTLMap[string, albumKey]
	asked     *tg.TTLMap[int64, []prompt]  // each user's questions about emoji, newest last
	wiped     *tg.TTLMap[int64, time.Time] // when the user deleted their data
	now       func() time.Time
}

func newStores(now func() time.Time) *stores {
	return &stores{
		drafts:    tg.NewTTLMap[string, draft](draftTTL, tg.MaxStoreEntries, now),
		used:      tg.NewTTLMap[string, int64](draftTTL, tg.MaxStoreEntries, now),
		locks:     make(map[int64]*dialogLock),
		last:      tg.NewTTLMap[int64, string](draftTTL, tg.MaxStoreEntries, now),
		titles:    tg.NewTTLMap[int64, titleWait](titleTTL, tg.MaxStoreEntries, now),
		renames:   tg.NewTTLMap[int64, renameDraft](draftTTL, tg.MaxStoreEntries, now),
		receipts:  tg.NewTTLMap[string, receiptPick](receiptTTL, tg.MaxStoreEntries, now),
		albums:    tg.NewTTLMap[albumKey, album](draftTTL, tg.MaxStoreEntries, now),
		albumToks: tg.NewTTLMap[string, albumKey](draftTTL, tg.MaxStoreEntries, now),
		asked:     tg.NewTTLMap[int64, []prompt](draftTTL, tg.MaxStoreEntries, now),
		wiped:     tg.NewTTLMap[int64, time.Time](draftTTL, tg.MaxStoreEntries, now),
		now:       now,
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

// forget drops everything held for the user: drafts, the newest image, a
// title wait, a rename preview, payment picks and albums.
func (s *stores) forget(user int64) {
	s.drafts.DeleteFunc(func(_ string, d draft) bool { return d.owner == user })
	s.used.DeleteFunc(func(_ string, owner int64) bool { return owner == user })
	s.last.Delete(user)
	s.titles.Delete(user)
	s.renames.Delete(user)
	s.dropPicks(user)
	s.forgetAlbums(user)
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
func (s *stores) putRename(user int64, pr stickerbot.RenamePreview, from listPage) string {
	tok := tg.NewToken()
	s.renames.Set(user, renameDraft{tok: tok, want: pr.Rename, room: pr.Room, from: from})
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

// discardImage ends the active image choice, including a choice whose
// mutation already started. Its own result can still finish.
func (s *stores) discardImage(user int64) {
	if tok, ok := s.last.Take(user); ok {
		s.drafts.Delete(tok)
		s.used.Set(tok, user)
	}
}

func (s *stores) beginImage(d draft) string {
	s.discardImage(d.owner)
	s.titles.Delete(d.owner)
	tok := tg.NewToken()
	s.last.Set(d.owner, tok)
	s.askedNow(d.owner, prompt{image: tok})
	return tok
}

func (s *stores) latest(tok string, user int64) bool {
	last, ok := s.last.Get(user)
	return ok && last == tok
}

// prompted records the current destination before new buttons can be used. Only
// here does a draft that moved to a new message become the newest prompt: one
// that was refused or taken is not recorded and must not get the typed emoji.
func (s *stores) prompted(tok string, d draft) {
	if d.image && d.lowest {
		s.askedNow(d.owner, prompt{image: tok})
	}
	d.lowest = false
	s.drafts.Set(tok, d)
	if d.image {
		s.last.Set(d.owner, tok)
	}
}

// setChoice stores d, a draft peeked while its preview is being made, with its
// new emoji or grid. It reports false if endRender was first: a draft put back
// then would wait for a render nobody makes.
func (s *stores) setChoice(tok string, d draft) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur, ok := s.drafts.Get(tok); !ok || cur.revision != d.revision {
		return false
	}
	s.prompted(tok, d)
	return true
}

// endRender removes a draft that still waits for the render of revision. It is
// the one change of an image made without its dialogue lock, by a render that
// could not get the lock in time.
func (s *stores) endRender(tok string, revision uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.drafts.TakeIf(tok, func(d draft) bool { return d.revision == revision })
	return ok
}

// take removes the user's draft, so a double tap acts once. The latest
// image token remains to decide whether its failure can restore a prompt.
func (s *stores) take(tok string, user int64, allow func(draft) bool) (draft, bool) {
	d, ok := s.drafts.TakeIf(tok, func(d draft) bool {
		return d.owner == user && allow(d) && (!d.image || s.latest(tok, user))
	})
	if ok {
		s.used.Set(tok, user)
		d.change()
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
