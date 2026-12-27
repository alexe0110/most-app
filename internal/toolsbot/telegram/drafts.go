package telegram

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"time"

	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/fileop"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// draftTTL is how long a draft lives after the last thing done with it.
const draftTTL = 15 * time.Minute

type phase int

const (
	phaseOpen    phase = iota // takes files and waits for an action
	phaseRunning              // an operation works on it
	phaseDone                 // the result was sent; «Обработать ещё» opens it again
)

// step is what an open draft shows the user.
type step int

const (
	stepMenu   step = iota // the actions
	stepRotate             // the angles
	stepKeep               // the question which pages to keep: the next text answers it
	stepDrop               // the same about the pages to remove
	stepInfo               // «О файле», with buttons of its own
	stepSize               // the sizes to compress to
	stepCustom             // the question about a size of the user's own: the next text answers it
	stepFormat             // the formats to compress a PNG in
)

// asks reports whether the next text answers the step.
func (s step) asks() bool { return s == stepKeep || s == stepDrop || s == stepCustom }

// before is where «Назад» leads.
func (s step) before() step {
	if s == stepCustom || s == stepFormat {
		return stepSize
	}
	return stepMenu
}

// message is one of the bot's with live buttons.
type message struct {
	id   int  // 0 when unknown
	file bool // a result: its button to Most Files outlives the draft
}

// draft is what a user has sent to be worked on. Its values are never changed in
// place, so a copy is safe to read outside the lock.
type draft struct {
	chat  int64
	files []source // of one kind, by message id; never empty
	phase phase
	tried bool // an attempt on the files has ended, whatever with: new ones do not join them
	step  step // of phaseOpen
	limit int  // of stepFormat: the size to compress to, in bytes
	// token is in the data of the draft's live buttons. Each change of the draft
	// makes a new one, so a button acts only on what its message described, and a
	// second tap finds nothing. It is random: a counter would repeat after a
	// restart and wake up old buttons.
	token string
	msg   message     // with the live buttons
	stale *time.Timer // forgets the draft, see put
}

// asksFormat reports whether there is a format to choose when compressing: a PNG may
// stay one, anything else becomes a JPG.
func (d draft) asksFormat() bool { return len(d.files) == 1 && d.files[0].typ == convert.FilePNG }

// joins reports whether in is added to the files of the draft instead of starting
// another one. Once an attempt has ended, only what belongs to them is: the rest of an
// album, or a message that Telegram has delivered twice. The next file is mostly sent
// instead of a bad one.
func (d draft) joins(in batch) bool {
	switch {
	case d.phase == phaseRunning || !in.together || d.files[0].kind != in.files[0].kind:
		return false
	case d.phase == phaseOpen && !d.tried:
		return true
	}
	return slices.ContainsFunc(in.files, func(f source) bool {
		return slices.ContainsFunc(d.files, func(have source) bool {
			return have.msgID == f.msgID || have.album != "" && have.album == f.album
		})
	})
}

func (d draft) bytes() int64 {
	var sum int64
	for _, f := range d.files {
		sum += f.size
	}
	return sum
}

// run is an operation in progress.
type run struct {
	token  string // of its draft
	cancel context.CancelFunc
}

// dialogs holds what the bot remembers between messages: a draft and at most one
// running operation per Telegram user. Memory only, no bytes. A restart costs
// sending the file again.
type dialogs struct {
	mu     sync.Mutex // makes each method one step
	drafts *tg.TTLMap[int64, draft]
	runs   map[int64]run // bounded by the update workers: an entry lives while its handler does
}

func newDialogs() *dialogs {
	return &dialogs{drafts: tg.NewTTLMap[int64, draft](draftTTL, tg.MaxStoreEntries, time.Now), runs: map[int64]run{}}
}

// put stores the draft and renews its life. TTLMap drops an expired entry only on
// the next access, so a timer looks it up when it expires: /privacy names the term.
// The timer starts before the entry is stored, hence the spare second: too early a
// look would find the entry alive, and there is no other.
func (s *dialogs) put(user int64, d draft) {
	if d.stale != nil {
		d.stale.Stop()
	}
	d.stale = time.AfterFunc(draftTTL+time.Second, func() { s.drafts.Get(user) })
	s.drafts.Set(user, d)
}

func (s *dialogs) drop(user int64, d draft) {
	if d.stale != nil {
		d.stale.Stop()
	}
	s.drafts.Delete(user)
}

// open returns the user's draft if it waits for an action or an answer.
func (s *dialogs) open(user int64) (draft, bool) {
	d, ok := s.drafts.Get(user)
	return d, ok && d.phase == phaseOpen
}

// added is what became of the files of a message or an album.
type added struct {
	draft          draft
	taken          int
	extra, tooMuch int // did not fit by number and by total size
	otherKind      int // cannot be in one draft with the ones that are
	// refusal is the answer when the bot does nothing with such files; the draft is
	// as it was.
	refusal string
}

// batch is files of one kind to put into a draft.
type batch struct {
	files    []source
	together bool // several of them can be worked on at once
	late     bool // the rest of their album is in the draft already
}

// add puts files into the user's draft, each once and as many as fit, or starts a new
// one with them: see joins. A late part of an album of another kind never replaces the
// album.
func (s *dialogs) add(user, chat int64, in batch) added {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.drafts.Get(user)
	d := draft{chat: chat, stale: old.stale}
	if old.phase != phaseRunning { // the buttons of a running one belong to its operation
		d.msg = old.msg
	}
	switch {
	case ok && old.joins(in):
		d.files, d.tried = slices.Clone(old.files), old.tried
	case ok && old.phase == phaseOpen && in.late && old.files[0].kind != in.files[0].kind:
		return added{otherKind: len(in.files)}
	}
	var res added
	for _, f := range in.files {
		switch {
		case slices.ContainsFunc(d.files, func(have source) bool { return have.msgID == f.msgID }):
			// Telegram delivered the message twice.
		case len(d.files) >= maxDraftFiles:
			res.extra++
		case d.bytes()+f.size > fileop.MaxPhotosBytes:
			res.tooMuch++
		default:
			d.files = append(d.files, f)
			res.taken++
		}
	}
	if res.taken == 0 {
		return res
	}
	slices.SortFunc(d.files, func(a, b source) int { return cmp.Compare(a.msgID, b.msgID) })
	d.token = tg.NewToken()
	s.put(user, d)
	res.draft = d
	return res
}

// shown records the message with the buttons of token and returns the one whose
// buttons are dead now, without an id if there is none: the message before it or,
// when the draft has changed meanwhile, msg itself.
func (s *dialogs) shown(user int64, token string, msg message) (dead message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.drafts.Get(user)
	if !ok || d.token != token {
		return msg
	}
	if d.msg.id != msg.id {
		dead = d.msg
	}
	d.msg = msg
	s.put(user, d)
	return dead
}
