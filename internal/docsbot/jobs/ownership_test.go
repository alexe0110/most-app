package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// countingLocker hands out the document lock and counts what is still held.
type countingLocker struct {
	err          error
	locks, held  int
	slotsCalls   int
	slotsWon     bool
	slotsErr     error
	slotsAsked   int
	sawLockedCtx bool
}

type lockedKey struct{}

func (l *countingLocker) LockCloudWork(ctx context.Context, _ docsbot.UserID, _ docsbot.DocumentID) (context.Context, func(), error) {
	l.locks++
	if l.err != nil {
		return ctx, nil, l.err
	}
	l.held++
	return context.WithValue(ctx, lockedKey{}, true), func() { l.held-- }, nil
}

func (l *countingLocker) TryOwnerSlot(ctx context.Context, _ docsbot.UserID, slots int) (bool, error) {
	l.slotsCalls++
	l.slotsAsked = slots
	l.sawLockedCtx, _ = ctx.Value(lockedKey{}).(bool)
	return l.slotsWon, l.slotsErr
}

func TestAcquireCloudWork(t *testing.T) {
	const user, other = docsbot.UserID("u"), docsbot.UserID("other")
	tests := []struct {
		name       string
		locker     countingLocker
		noGate     bool
		running    map[docsbot.UserID]int // this process's running jobs before the call
		wantErr    bool
		wantSnooze [2]time.Duration // [min, max]; zero for no snooze
		wantLocks  int
		wantSlots  int
	}{
		{name: "no gate takes only the document lock", noGate: true, wantLocks: 1},
		{name: "free owner slot", locker: countingLocker{slotsWon: true}, wantLocks: 1, wantSlots: 1},
		{name: "other owner's jobs do not count", locker: countingLocker{slotsWon: true}, running: map[docsbot.UserID]int{other: 1}, wantLocks: 1, wantSlots: 1},
		{
			name:    "process share full snoozes before opening a session",
			running: map[docsbot.UserID]int{user: 1}, wantSnooze: [2]time.Duration{ownerRetry, 2 * ownerRetry},
		},
		{
			name:   "fleet slots busy snoozes and frees the document lock",
			locker: countingLocker{}, wantSnooze: [2]time.Duration{ownerRetry, 2 * ownerRetry}, wantLocks: 1, wantSlots: 1,
		},
		{
			name:   "busy document snoozes as before",
			locker: countingLocker{err: docsbot.ErrCloudBusy}, wantSnooze: [2]time.Duration{5 * time.Second, 5 * time.Second}, wantLocks: 1,
		},
		{name: "lock error fails the job", locker: countingLocker{err: errors.New("db down")}, wantErr: true, wantLocks: 1},
		{name: "slot error fails the job", locker: countingLocker{slotsErr: errors.New("db down")}, wantErr: true, wantLocks: 1, wantSlots: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			locker := tt.locker
			var gate *OwnerGate
			if !tt.noGate {
				gate = NewOwnerGate(&locker, 1)
				for u, n := range tt.running {
					gate.running[u] = n
				}
			}

			ctx, release, err := acquireCloudWork(t.Context(), &locker, gate, slog.New(slog.DiscardHandler), user, "d")

			require.Equal(t, tt.wantLocks, locker.locks)
			require.Equal(t, tt.wantSlots, locker.slotsCalls)
			if tt.wantSlots > 0 {
				require.True(t, locker.sawLockedCtx, "the slot is taken on the document lock's session")
				require.Equal(t, 1, locker.slotsAsked)
			}
			var snooze *river.JobSnoozeError
			switch {
			case tt.wantSnooze[1] > 0:
				require.ErrorAs(t, err, &snooze)
				require.GreaterOrEqual(t, snooze.Duration, tt.wantSnooze[0])
				require.LessOrEqual(t, snooze.Duration, tt.wantSnooze[1])
			case tt.wantErr:
				require.Error(t, err)
				require.False(t, errors.As(err, &snooze), "a database error is retried, not snoozed")
			default:
				require.NoError(t, err)
				require.Equal(t, 1, locker.held)
				if gate != nil {
					require.Equal(t, 1, gate.running[user])
				}
				require.NotNil(t, ctx.Value(lockedKey{}))
				release()
			}
			require.Zero(t, locker.held, "the document lock is released")
			if gate != nil {
				require.Equal(t, tt.running[user], gate.running[user], "only the call's own count is undone")
				if tt.running == nil {
					require.Empty(t, gate.running, "no entry outlives its job")
				}
			}
		})
	}
}

func TestOwnerGateCapsConcurrentJobsOfOneOwner(t *testing.T) {
	const perOwner, callers = 2, 64
	gate := NewOwnerGate(nil, perOwner)
	var inside, peak, admitted atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range callers {
		user := docsbot.UserID("a")
		if i%2 == 1 {
			user = "b"
		}
		wg.Go(func() {
			<-start
			if !gate.enter(user) {
				return
			}
			admitted.Add(1)
			if user == "a" {
				n := inside.Add(1)
				for {
					p := peak.Load()
					if n <= p || peak.CompareAndSwap(p, n) {
						break
					}
				}
				inside.Add(-1)
			}
			gate.leave(user)
		})
	}
	close(start)
	wg.Wait()
	require.LessOrEqual(t, peak.Load(), int32(perOwner))
	require.Positive(t, admitted.Load())
	require.Empty(t, gate.running, "every entry is removed once its jobs end")
}

func TestLogStartedCarriesQueueMeasurements(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	job := &rivertype.JobRow{ID: 7, Attempt: 1, Priority: backlogPriority, CreatedAt: time.Now().Add(-2 * time.Second)}

	logStarted(t.Context(), log, "upload started", job, "user_id", "u", "doc_id", "d")

	var entry map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &entry))
	require.Equal(t, "upload started", entry["msg"])
	require.EqualValues(t, 7, entry["job_id"])
	require.EqualValues(t, backlogPriority, entry["priority"])
	require.GreaterOrEqual(t, entry["queue_wait_ms"], float64(2000))
	require.Equal(t, "d", entry["doc_id"])
}

// slotLocker is a fleet of slots shared by concurrent callers.
type slotLocker struct {
	mu          sync.Mutex
	free        int
	held, peak  int
	lockedByDoc map[docsbot.DocumentID]bool
}

func (l *slotLocker) LockCloudWork(ctx context.Context, _ docsbot.UserID, id docsbot.DocumentID) (context.Context, func(), error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.lockedByDoc[id] {
		return ctx, nil, docsbot.ErrCloudBusy
	}
	l.lockedByDoc[id] = true
	return ctx, func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		delete(l.lockedByDoc, id)
	}, nil
}

func (l *slotLocker) TryOwnerSlot(context.Context, docsbot.UserID, int) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.free == 0 {
		return false, nil
	}
	l.free--
	l.held++
	l.peak = max(l.peak, l.held)
	return true, nil
}

func (l *slotLocker) giveBack() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.free++
	l.held--
}

func TestAcquireCloudWorkConcurrentNeverExceedsOwnerShare(t *testing.T) {
	const perOwner, callers = 2, 48
	locker := &slotLocker{free: perOwner, lockedByDoc: make(map[docsbot.DocumentID]bool)}
	gate := NewOwnerGate(locker, perOwner)
	var inside, peak atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range callers {
		wg.Go(func() {
			<-start
			id := docsbot.DocumentID(fmt.Sprintf("d%d", i))
			_, release, err := acquireCloudWork(t.Context(), locker, gate, slog.New(slog.DiscardHandler), "u", id)
			if err != nil {
				var snooze *river.JobSnoozeError
				if !errors.As(err, &snooze) {
					t.Errorf("refusal must be a snooze, got %v", err)
				}
				return
			}
			n := inside.Add(1)
			for {
				p := peak.Load()
				if n <= p || peak.CompareAndSwap(p, n) {
					break
				}
			}
			inside.Add(-1)
			locker.giveBack()
			release()
		})
	}
	close(start)
	wg.Wait()
	require.LessOrEqual(t, peak.Load(), int32(perOwner))
	require.LessOrEqual(t, locker.peak, perOwner)
	require.Empty(t, gate.running, "no entry outlives its job")
	require.Empty(t, locker.lockedByDoc, "every document lock is released")
}

// A job that releases twice frees only its own place: the owner's other job
// keeps its count and its document lock.
func TestAcquireCloudWorkReleaseTwiceUndoesOnlyItsOwnPlace(t *testing.T) {
	locker := countingLocker{slotsWon: true}
	gate := NewOwnerGate(&locker, 2)
	log := slog.New(slog.DiscardHandler)
	_, first, err := acquireCloudWork(t.Context(), &locker, gate, log, "u", "d1")
	require.NoError(t, err)
	_, second, err := acquireCloudWork(t.Context(), &locker, gate, log, "u", "d2")
	require.NoError(t, err)

	first()
	first()

	require.Equal(t, 1, gate.running["u"], "the other job keeps its place")
	require.Equal(t, 1, locker.held, "the other job keeps its document lock")
	second()
	require.Empty(t, gate.running)
	require.Zero(t, locker.held)
}

func TestOwnerGateLeaveWithoutEnterNeverGoesNegative(t *testing.T) {
	gate := NewOwnerGate(nil, 1)
	gate.leave("u")
	gate.leave("u")
	require.Empty(t, gate.running)
	require.True(t, gate.enter("u"), "a stray leave does not eat the owner's share")
	require.False(t, gate.enter("u"))
}

func TestOwnerGateNilCapsNothing(t *testing.T) {
	var gate *OwnerGate
	for range 10 {
		require.True(t, gate.enter("u"))
	}
	gate.leave("u")
	ok, err := gate.takeSlot(t.Context(), "u")
	require.NoError(t, err)
	require.True(t, ok)
}
