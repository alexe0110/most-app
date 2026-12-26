package telegram

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"time"

	"github.com/alexe0110/most-app/internal/platform/fileop"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// draftTTL is how long a draft lives after the last thing done with it.
const draftTTL = 15 * time.Minute

type phase int

const (
	phaseOpen    phase = iota // takes images and waits for an action
	phaseRunning              // an operation works on it
	phaseDone                 // the result was sent; «Ещё раз» opens it again
)

// draft is what a user has sent to be worked on. Its values are never changed in
// place, so a copy is safe to read outside the lock.
type draft struct {
	chat   int64
	images []image // by message id
	phase  phase
	// token is in the data of the draft's live buttons. Each change of the draft
	// makes a new one, so a button acts only on what its message described, and a
	// second tap finds nothing. It is random: a counter would repeat after a
	// restart and wake up old buttons.
	token string
	msg   int         // the message with the live buttons; 0 when unknown
	stale *time.Timer // forgets the draft, see put
}

func (d draft) bytes() int64 {
	var sum int64
	for _, img := range d.images {
		sum += img.size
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

// open reports whether the user has a draft that waits for an action.
func (s *dialogs) open(user int64) bool {
	d, ok := s.drafts.Get(user)
	return ok && d.phase == phaseOpen
}

// added is what became of the images of a message or an album.
type added struct {
	draft          draft
	taken          int
	extra, tooMuch int // did not fit by number and by total size
	// refusal is the answer when the bot does nothing with such images; the draft
	// is as it was.
	refusal string
}

// add puts images into the user's open draft, each once and as many as fit. With
// no open draft, or when only one image can be worked on (together is false), they
// start a new one.
func (s *dialogs) add(user, chat int64, images []image, together bool) added {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.drafts.Get(user)
	d := draft{chat: chat, stale: old.stale}
	if old.phase != phaseRunning { // the buttons of a running one belong to its operation
		d.msg = old.msg
	}
	if ok && old.phase == phaseOpen && together {
		d.images = slices.Clone(old.images)
	}
	var res added
	for _, img := range images {
		switch {
		case slices.ContainsFunc(d.images, func(have image) bool { return have.msgID == img.msgID }):
			// Telegram delivered the message twice.
		case len(d.images) >= fileop.MaxPhotos:
			res.extra++
		case d.bytes()+img.size > fileop.MaxPhotosBytes:
			res.tooMuch++
		default:
			d.images = append(d.images, img)
			res.taken++
		}
	}
	if res.taken == 0 {
		return res
	}
	slices.SortFunc(d.images, func(a, b image) int { return cmp.Compare(a.msgID, b.msgID) })
	d.token = tg.NewToken()
	s.put(user, d)
	res.draft = d
	return res
}

// shown records the message with the buttons of token and returns the one whose
// buttons are dead now, 0 if there is none: the message before it or, when the
// draft has changed meanwhile, msg itself.
func (s *dialogs) shown(user int64, token string, msg int) (dead int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.drafts.Get(user)
	if !ok || d.token != token {
		return msg
	}
	if d.msg != msg {
		dead = d.msg
	}
	d.msg = msg
	s.put(user, d)
	return dead
}

// tap is whether a button may act.
type tap int

const (
	tapOK    tap = iota
	tapGone      // there is no draft: it expired, was dropped or lost in a restart
	tapMoved     // the draft has newer buttons
	tapBusy      // an operation of the user is running
)

// find returns the user's draft if token is its live one. The caller holds mu.
func (s *dialogs) find(user int64, token string) (draft, tap) {
	d, ok := s.drafts.Get(user)
	switch {
	case !ok:
		return draft{}, tapGone
	case d.token != token:
		return draft{}, tapMoved
	}
	return d, tapOK
}

// claim starts an operation on the open draft of token: only one tap gets it, and
// a user has one operation at a time. msg is the message of the button. The
// caller must settle or end the run.
func (s *dialogs) claim(user int64, token string, msg int, cancel context.CancelFunc) (draft, tap) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, busy := s.runs[user]; busy {
		return draft{}, tapBusy
	}
	d, res := s.find(user, token)
	if res != tapOK {
		return draft{}, res
	}
	if d.phase != phaseOpen {
		return draft{}, tapMoved
	}
	d.phase, d.token, d.msg = phaseRunning, tg.NewToken(), msg
	s.put(user, d)
	s.runs[user] = run{token: d.token, cancel: cancel}
	return d, tapOK
}

// end forgets the run of token.
func (s *dialogs) end(user int64, token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.endLocked(user, token)
}

func (s *dialogs) endLocked(user int64, token string) {
	if s.runs[user].token == token {
		delete(s.runs, user)
	}
}

// holds reports whether token is still the live one of the user's draft.
func (s *dialogs) holds(user int64, token string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, res := s.find(user, token)
	return res == tapOK
}

// settle ends the run of token and moves its draft on: to phaseDone with the
// button for a repeat in msg, or back to phaseOpen with a new token. ok is false
// when the draft is not there any more: dropped, expired or replaced by another.
func (s *dialogs) settle(user int64, token string, to phase, msg int) (d draft, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.endLocked(user, token)
	d, res := s.find(user, token)
	if res != tapOK {
		return draft{}, false
	}
	d.phase, d.msg = to, msg
	if to == phaseOpen {
		d.token = tg.NewToken()
	}
	s.put(user, d)
	return d, true
}

// reopen lets the user choose an action for the same images again. The button may
// be tapped before the bot learns that the file has arrived: the operation has to
// settle its draft first.
func (s *dialogs) reopen(user int64, token string) (draft, tap) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, res := s.find(user, token)
	if res != tapOK {
		return draft{}, res
	}
	if d.phase == phaseRunning {
		return draft{}, tapBusy
	}
	d.phase, d.token = phaseOpen, tg.NewToken()
	s.put(user, d)
	return d, tapOK
}

// abandoned is what a cancel has ended.
type abandoned struct {
	running bool // an operation, which says so itself in its message
	open    bool // a draft that waited for an action
	msg     int  // the message with live buttons that nobody will change; 0: none
}

// cancel drops the user's draft and stops the running operation.
func (s *dialogs) cancel(user int64) abandoned {
	s.mu.Lock()
	defer s.mu.Unlock()
	var res abandoned
	if r, ok := s.runs[user]; ok {
		r.cancel()
		res.running = true
	}
	if d, ok := s.drafts.Get(user); ok {
		s.drop(user, d)
		res.open = d.phase == phaseOpen
		if d.phase != phaseRunning {
			res.msg = d.msg
		}
	}
	return res
}

// cancelTap is cancel by the button of token, which stops only what its message
// is about.
func (s *dialogs) cancelTap(user int64, token string) (abandoned, tap) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, res := s.find(user, token)
	if res == tapOK && d.phase == phaseDone {
		return abandoned{}, tapMoved // the file is out already
	}
	if res == tapOK {
		s.drop(user, d)
	}
	if r, ok := s.runs[user]; ok && r.token == token {
		r.cancel()
		return abandoned{running: true}, tapOK
	}
	return abandoned{open: res == tapOK}, res
}
