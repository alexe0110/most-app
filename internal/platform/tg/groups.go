package tg

import (
	"sync"
	"time"
)

// AfterFunc schedules f to run after d and returns a function that cancels it
// (reporting whether it was cancelled in time), like time.AfterFunc. A bot
// passes Bot.AfterFunc, which shutdown waits for; tests pass a manual one.
type AfterFunc func(d time.Duration, f func()) (stop func() bool)

// GroupLimits bound the groups of a Groups.
type GroupLimits struct {
	Quiet    time.Duration // a group ends this long after its last part
	Lifetime time.Duration // and at the latest this long after its first one; 0: no such limit
	Open     int           // groups collected at once; the oldest one ends early to make room
}

// Groups collects parts that arrive one by one, like the messages of a Telegram
// album, whose size nobody announces, and hands each group over once, when no
// more parts seem to come. It knows nothing about the parts: V is whatever the
// bot gathers. Memory only: a restart forgets the open groups.
type Groups[K comparable, V any] struct {
	mu     sync.Mutex // guards open and the values in it
	open   map[K]*openGroup[V]
	limits GroupLimits
	after  AfterFunc
}

type openGroup[V any] struct {
	v     V
	since time.Time // the first part
	due   time.Time // when the timer ends the group
	stop  func() bool
	flush func(V)
}

// NewGroups makes an empty Groups; a nil after is time.AfterFunc.
func NewGroups[K comparable, V any](limits GroupLimits, after AfterFunc) *Groups[K, V] {
	if after == nil {
		after = func(d time.Duration, f func()) func() bool { return time.AfterFunc(d, f).Stop }
	}
	return &Groups[K, V]{open: map[K]*openGroup[V]{}, limits: limits, after: after}
}

// Add applies update to the group of key, opening it if needed, and puts off its
// end. flush gets the group's value once, on the timer's goroutine; if parts
// brought different ones, the latest is used. A part that comes after that opens
// a new group. update runs under a lock and must not call the Groups.
func (g *Groups[K, V]) Add(key K, update func(*V), flush func(V)) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	o := g.open[key]
	if o == nil {
		if len(g.open) >= g.limits.Open {
			g.endOldest()
		}
		o = &openGroup[V]{since: now}
		g.open[key] = o
	}
	update(&o.v)
	o.flush = flush
	due := now.Add(g.limits.Quiet)
	if end := o.since.Add(g.limits.Lifetime); g.limits.Lifetime > 0 && due.After(end) {
		due = end
	}
	if o.stop != nil {
		if due.Equal(o.due) {
			return // the lifetime decides now: re-arming could only delay it
		}
		o.stop()
	}
	o.due = due
	o.stop = g.after(due.Sub(now), func() { g.end(key, o) })
}

// end hands the group over unless it already was, or was dropped: a timer that
// could not be stopped in time finds another group, or none, under the key.
func (g *Groups[K, V]) end(key K, o *openGroup[V]) {
	g.mu.Lock()
	if g.open[key] != o {
		g.mu.Unlock()
		return
	}
	delete(g.open, key)
	g.mu.Unlock()
	o.flush(o.v) // out of the map, nobody changes it any more
}

// endOldest makes room by ending the oldest group now. The caller holds mu, so
// the flush gets a goroutine of its own, by the timer.
func (g *Groups[K, V]) endOldest() {
	var key K
	var oldest *openGroup[V]
	for k, o := range g.open {
		if oldest == nil || o.since.Before(oldest.since) {
			key, oldest = k, o
		}
	}
	if oldest == nil {
		return
	}
	delete(g.open, key)
	oldest.stop()
	g.after(0, func() { oldest.flush(oldest.v) })
}

// Drop forgets the open groups whose key matches; they are never handed over.
func (g *Groups[K, V]) Drop(match func(K) bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for key, o := range g.open {
		if match(key) {
			o.stop()
			delete(g.open, key)
		}
	}
}

// Len is the number of open groups. For tests and diagnostics.
func (g *Groups[K, V]) Len() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.open)
}
