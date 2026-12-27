package telegram

import (
	"context"
	"slices"

	"github.com/alexe0110/most-app/internal/platform/tg"
)

// What taps do with a draft and the operation on it.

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

// peek returns the open draft of token.
func (s *dialogs) peek(user int64, token string) (draft, tap) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.findOpen(user, token)
}

// findOpen is find for a draft that waits for the user. The caller holds mu.
func (s *dialogs) findOpen(user int64, token string) (draft, tap) {
	d, res := s.find(user, token)
	if res == tapOK && d.phase != phaseOpen {
		return draft{}, tapMoved
	}
	return d, res
}

// turn shows another step of the open draft of token.
func (s *dialogs) turn(user int64, token string, to next) (draft, tap) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, res := s.findOpen(user, token)
	if res != tapOK {
		return draft{}, res
	}
	d.step, d.limit, d.token, d.msg = to.step, to.limit, tg.NewToken(), to.msg
	s.put(user, d)
	return d, tapOK
}

// claim starts an operation on the open draft of token: only one tap gets it, and
// a user has one operation at a time. msg is the message of the button. The
// draft it returns keeps the step it was at. The caller must settle or end the run.
func (s *dialogs) claim(user int64, token string, msg int, cancel context.CancelFunc) (draft, tap) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, busy := s.runs[user]; busy {
		return draft{}, tapBusy
	}
	d, res := s.findOpen(user, token)
	if res != tapOK {
		return draft{}, res
	}
	d.phase, d.token, d.msg = phaseRunning, tg.NewToken(), message{id: msg}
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

// next is where a draft goes: to another step or after an operation.
type next struct {
	phase phase
	tried bool // an attempt has ended
	step  step
	limit int     // of stepFormat
	msg   message // with the live buttons
	pages int     // of the only file, if they have been counted
}

// settle ends the run of token and moves its draft on. An open draft gets a new token,
// except at stepInfo: the buttons of that screen are out already, like the one for a
// repeat of phaseDone. ok is false when the draft is not there any more: dropped,
// expired or replaced by another.
func (s *dialogs) settle(user int64, token string, to next) (d draft, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.endLocked(user, token)
	d, res := s.find(user, token)
	if res != tapOK {
		return draft{}, false
	}
	d.phase, d.step, d.limit, d.msg = to.phase, to.step, to.limit, to.msg
	d.tried = d.tried || to.tried
	if to.phase == phaseOpen && to.step != stepInfo {
		d.token = tg.NewToken()
	}
	if to.pages > 0 {
		d.files = slices.Clone(d.files)
		d.files[0].pages = to.pages
	}
	s.put(user, d)
	return d, true
}

// reopen lets the user choose an action for the same files again. The button may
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
	d.phase, d.step, d.token = phaseOpen, stepMenu, tg.NewToken()
	s.put(user, d)
	return d, tapOK
}

// abandoned is what a cancel has ended.
type abandoned struct {
	running bool    // an operation, which says so itself in its message
	open    bool    // a draft that waited for an action
	msg     message // with live buttons that nobody will change, if there is one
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
