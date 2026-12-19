package stickerbottest

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"
)

// Script is opt-in behavior shared by the fakes: a method can fail, lose its
// answer after taking effect, or hold its calls at a gate, and every call is
// recorded in order. The zero value answers normally. A fake embeds it, so a
// test writes sets.Fail("Create", err) or repo.Count("SetPackCount").
type Script struct {
	mu    sync.Mutex // guards every field; separate from the fake's own so a gate never holds it
	calls []string
	fail  map[string]error
	lose  map[string]error
	gates map[string]*Gate
}

// Fail makes every later call of method fail with err before any effect, as
// when the backend rejects the request. A nil err clears it.
func (s *Script) Fail(method string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fail = scripted(s.fail, method, err)
}

// Lose makes every later call of method take effect and then return err: the
// answer is lost after success, as with a timeout after Telegram already acted.
// A nil err clears it.
func (s *Script) Lose(method string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lose = scripted(s.lose, method, err)
}

func scripted(m map[string]error, method string, err error) map[string]error {
	if err == nil {
		delete(m, method)
		return m
	}
	if m == nil {
		m = map[string]error{}
	}
	m[method] = err
	return m
}

// Block makes later calls of method wait at the returned gate until it is
// released, so a test can act while a call is in flight. Blocking the method
// again releases its previous gate, so no call stays held at a gate the test
// no longer uses.
func (s *Script) Block(method string) *Gate {
	g := NewGate()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gates == nil {
		s.gates = map[string]*Gate{}
	}
	if old := s.gates[method]; old != nil {
		old.Release()
	}
	s.gates[method] = g
	return g
}

// Calls lists the names of the methods called so far, oldest first.
func (s *Script) Calls() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}

// Count is how many times method was called, failed calls included.
func (s *Script) Count(method string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, c := range s.calls {
		if c == method {
			n++
		}
	}
	return n
}

// before runs at the start of a fake's method, before it takes the fake's own
// lock: it records the call, fails a done ctx as a real adapter would, waits
// at the method's gate and returns the Fail error.
func (s *Script) before(ctx context.Context, method string) error {
	s.mu.Lock()
	s.calls = append(s.calls, method)
	gate := s.gates[method]
	s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if gate != nil {
		if err := gate.Wait(ctx); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fail[method]
}

// after runs on a fake method's success path, once the effect is done, and
// returns the Lose error.
func (s *Script) after(method string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lose[method]
}

// HangGuard bounds a wait that only fails a test which would otherwise hang;
// nothing waits for it to pass.
const HangGuard = 5 * time.Second

// Gate holds calls until it is released, so a test can act while a call is in
// flight. Make it with NewGate or Script.Block.
type Gate struct {
	entered  chan time.Time // the deadline of each arriving call's ctx
	released chan struct{}
	once     sync.Once
}

// NewGate returns a gate that holds calls until Release.
func NewGate() *Gate {
	return &Gate{entered: make(chan time.Time), released: make(chan struct{})}
}

// Release lets held and later calls through. Calling it again does nothing.
func (g *Gate) Release() { g.once.Do(func() { close(g.released) }) }

// Wait holds a call at the gate: it reports the arrival to RequireEntered,
// then returns nil once the gate is released, or ctx.Err() if ctx is done
// first. Fakes and fake servers call it where the real backend would be slow.
func (g *Gate) Wait(ctx context.Context) error {
	deadline, _ := ctx.Deadline()
	select {
	case g.entered <- deadline:
	case <-g.released:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-g.released:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// RequireEntered waits for the next call to reach the gate and fails t if
// none does within HangGuard; it returns the deadline of the call's ctx, zero
// if it has none. Call it from the test's goroutine. A call does not wait to
// be seen once the gate is released or its ctx is done, so a test that never
// calls this does not hang.
func (g *Gate) RequireEntered(t testing.TB) (deadline time.Time) {
	t.Helper()
	select {
	case deadline = <-g.entered:
	case <-time.After(HangGuard):
		t.Fatal("the call never reached the gate")
	}
	return deadline
}

// RequireReturn waits for a call running in another goroutine to send its
// error on errs and returns it; it fails t if none comes within HangGuard.
// Call it from the test's goroutine.
func RequireReturn(t testing.TB, errs <-chan error) error {
	t.Helper()
	select {
	case err := <-errs:
		return err
	case <-time.After(HangGuard):
		t.Fatal("the call did not return")
		return nil
	}
}
