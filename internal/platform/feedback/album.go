package feedback

import (
	"slices"
	"sync"
	"time"
)

// album is the parts of one album seen so far: ids only, never content.
type album struct {
	req         request
	unsupported bool
	ids         []int
	stop        func() bool
}

// buffer debounces the parts of albums. Entries live for one debounce interval.
type buffer struct {
	mu       sync.Mutex
	after    AfterFunc
	debounce time.Duration
	m        map[string]*album
}

func newBuffer(after AfterFunc, debounce time.Duration) *buffer {
	return &buffer{after: after, debounce: debounce, m: map[string]*album{}}
}

// add applies update to the album and re-arms the flush timer; flush runs once,
// debounce after the last part, with a snapshot of the album, ids ascending.
func (f *buffer) add(key string, update func(*album), flush func(album)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := f.m[key]
	if a == nil {
		a = &album{}
		f.m[key] = a
	}
	update(a)
	if a.stop != nil {
		a.stop()
	}
	a.stop = f.after(f.debounce, func() {
		f.mu.Lock()
		if f.m[key] != a {
			f.mu.Unlock()
			return
		}
		delete(f.m, key)
		snapshot := *a
		f.mu.Unlock()
		slices.Sort(snapshot.ids)
		flush(snapshot)
	})
}
