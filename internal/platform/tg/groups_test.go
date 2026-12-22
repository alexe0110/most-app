package tg

import (
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

// manualTimer records what would be scheduled; the test runs it.
type manualTimer struct {
	mu     sync.Mutex
	timers []*manualEntry
}

type manualEntry struct {
	d       time.Duration
	f       func()
	stopped bool
}

func (m *manualTimer) after(d time.Duration, f func()) func() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := &manualEntry{d: d, f: f}
	m.timers = append(m.timers, e)
	return func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		was := !e.stopped
		e.stopped = true
		return was
	}
}

// delays lists every wait asked for, stopped ones included.
func (m *manualTimer) delays() []time.Duration {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []time.Duration
	for _, e := range m.timers {
		out = append(out, e.d)
	}
	return out
}

// fire runs the timers that were not stopped, once.
func (m *manualTimer) fire() {
	m.mu.Lock()
	var due []func()
	for _, e := range m.timers {
		if !e.stopped {
			e.stopped = true
			due = append(due, e.f)
		}
	}
	m.mu.Unlock()
	for _, f := range due {
		f()
	}
}

const quiet = 1500 * time.Millisecond

func appendTo(n int) func(*[]int) { return func(v *[]int) { *v = append(*v, n) } }

func TestGroups_latePartPutsTheEndOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		timer := &manualTimer{}
		g := NewGroups[string, []int](GroupLimits{Quiet: quiet, Open: 10}, timer.after)
		var flushed [][]int
		flush := func(v []int) { flushed = append(flushed, v) }

		g.Add("a", appendTo(1), flush)
		time.Sleep(time.Second)
		g.Add("a", appendTo(2), flush)
		require.Equal(t, []time.Duration{quiet, quiet}, timer.delays())
		require.True(t, timer.timers[0].stopped, "the first wait is over")

		// The first timer fired before it could be stopped: it takes the group,
		// both parts in it, and the second one finds nothing.
		timer.timers[0].f()
		timer.fire()
		require.Equal(t, [][]int{{1, 2}}, flushed)
		require.Zero(t, g.Len())

		g.Add("a", appendTo(3), flush)
		timer.fire()
		require.Equal(t, [][]int{{1, 2}, {3}}, flushed, "a part after the end opens a new group")
	})
}

func TestGroups_lifetime(t *testing.T) {
	tests := []struct {
		name     string
		lifetime time.Duration
		parts    int
		want     time.Duration // from the first part to the first end; they come a second apart
	}{
		{"ends despite constant arrivals", 10 * time.Second, 30, 10 * time.Second},
		{"a short album ends after the quiet time", 10 * time.Second, 3, 2*time.Second + quiet},
		{"the end is not put off beyond it", 10 * time.Second, 10, 10 * time.Second},
		{"none", 0, 30, 29*time.Second + quiet},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				g := NewGroups[string, []int](GroupLimits{Quiet: quiet, Lifetime: tt.lifetime, Open: 10}, nil)
				start := time.Now()
				var mu sync.Mutex
				var ends []time.Duration
				var got []int
				for i := range tt.parts {
					if i > 0 {
						time.Sleep(time.Second)
					}
					g.Add("a", appendTo(i), func(v []int) {
						mu.Lock()
						defer mu.Unlock()
						ends = append(ends, time.Since(start))
						got = append(got, v...)
					})
				}
				time.Sleep(time.Minute)
				synctest.Wait()

				mu.Lock()
				defer mu.Unlock()
				require.Equal(t, tt.want, ends[0])
				require.Len(t, got, tt.parts, "no part is lost")
				require.True(t, slices.IsSorted(got))
			})
		})
	}
}

func TestGroups_capEndsTheOldest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		timer := &manualTimer{}
		g := NewGroups[string, []int](GroupLimits{Quiet: quiet, Open: 2}, timer.after)
		flushed := map[string][]int{}
		add := func(key string, n int) {
			g.Add(key, appendTo(n), func(v []int) { flushed[key] = append(flushed[key], v...) })
			time.Sleep(time.Millisecond)
		}
		add("a", 1)
		add("b", 2)
		add("a", 3)
		add("c", 4)

		require.Equal(t, 2, g.Len())
		require.Contains(t, timer.delays(), time.Duration(0), "the oldest ends at once")
		timer.fire()
		require.Equal(t, map[string][]int{"a": {1, 3}, "b": {2}, "c": {4}}, flushed, "early, but whole and once")
	})
}

func TestGroups_drop(t *testing.T) {
	timer := &manualTimer{}
	g := NewGroups[string, []int](GroupLimits{Quiet: quiet, Open: 10}, timer.after)
	var flushed []string
	for _, key := range []string{"u1:a", "u1:b", "u2:a"} {
		g.Add(key, appendTo(1), func([]int) { flushed = append(flushed, key) })
	}

	g.Drop(func(key string) bool { return key[:2] == "u1" })
	timer.timers[0].f() // had fired already when the group was dropped
	timer.fire()

	require.Equal(t, []string{"u2:a"}, flushed)
	require.Zero(t, g.Len())
}

func TestGroups_differentKeysAreIndependent(t *testing.T) {
	timer := &manualTimer{}
	g := NewGroups[string, int](GroupLimits{Quiet: quiet, Open: 10}, timer.after)
	got := map[string]int{}
	for _, key := range []string{"u1:a", "u2:a", "u1:b"} {
		g.Add(key, func(n *int) { *n++ }, func(n int) { got[key] += n })
	}
	timer.fire()
	require.Equal(t, map[string]int{"u1:a": 1, "u2:a": 1, "u1:b": 1}, got)
}

// Many parts of one group arriving at once (run with -race): none is lost, none
// is handed over twice, and the group ends once, not once per part.
func TestGroups_concurrentAddsAreNotLost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := NewGroups[string, int](GroupLimits{Quiet: quiet, Open: 10}, nil)
		const n = 200
		var parts, flushes atomic.Int64
		for range n {
			go g.Add("a", func(v *int) { *v++ }, func(v int) {
				flushes.Add(1)
				parts.Add(int64(v))
			})
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		require.EqualValues(t, n, parts.Load())
		require.EqualValues(t, 1, flushes.Load())
		require.Zero(t, g.Len(), "nothing is kept after the end")
	})
}

// Parts keep arriving while the timers end the groups: every part is in exactly
// one of them.
func TestGroups_addsRaceTheEnd(t *testing.T) {
	g := NewGroups[int, int](GroupLimits{Quiet: time.Microsecond, Lifetime: 10 * time.Microsecond, Open: 2}, nil)
	const n = 2000
	var parts atomic.Int64
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() { g.Add(i%4, func(v *int) { *v++ }, func(v int) { parts.Add(int64(v)) }) })
	}
	wg.Wait()
	require.Eventually(t, func() bool { return parts.Load() == n }, 5*time.Second, time.Millisecond)
}
