package admission

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// DefaultSlots is the conservative per-process capacity.
	DefaultSlots = 1
	// MaxSlots is the largest capacity supported before further sizing.
	MaxSlots  = 2
	queueSize = 4
	queueWait = 3 * time.Second
	userCap   = 4096
	userTTL   = 10 * time.Minute
	burst     = 24
	refill    = 5 * time.Second
)

// Costs reflect the relative work of a single file and a batch/large render.
const (
	Single = 1
	Batch  = 3
)

var (
	// ErrBusy means the process has no available admission capacity.
	ErrBusy = errors.New("media admission: busy")
	// ErrUserBusy means this user already has queued or running work.
	ErrUserBusy = errors.New("media admission: user busy")
	// ErrRate means this user's burst budget is exhausted. A refusal that ends by
	// itself is a *RateError, which matches ErrRate.
	ErrRate = errors.New("media admission: rate limited")
)

// RateError is ErrRate with the time until the same operation is affordable.
type RateError struct {
	RetryAfter time.Duration
}

func (e *RateError) Error() string {
	return fmt.Sprintf("%v, retry after %s", ErrRate, e.RetryAfter)
}

// Is makes a RateError match ErrRate.
func (e *RateError) Is(target error) bool { return target == ErrRate }

// Rejected reports whether an operation should be retried later.
func Rejected(err error) bool {
	return errors.Is(err, ErrBusy) || errors.Is(err, ErrUserBusy) || errors.Is(err, ErrRate)
}

type account struct {
	credit   int
	refilled time.Time
	seen     time.Time
	active   bool
}

// Budget is shared by every media entry point in one bot process.
type Budget struct {
	slots chan struct{}
	queue chan struct{}
	mu    sync.Mutex
	users map[string]*account
	now   func() time.Time
	log   *slog.Logger
}

// New creates a per-process budget. An omitted clock uses real time.
func New(slots int, log *slog.Logger, now func() time.Time) *Budget {
	if slots < DefaultSlots || slots > MaxSlots {
		slots = DefaultSlots
	}
	if now == nil {
		now = time.Now
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Budget{slots: make(chan struct{}, slots), queue: make(chan struct{}, queueSize),
		users: make(map[string]*account), log: log, now: now}
}

// Acquire reserves one user's expensive operation, then waits briefly for
// process capacity. No input bytes should be fetched until it succeeds.
func (b *Budget) Acquire(ctx context.Context, user string, cost int) (context.Context, func(), error) {
	r, err := b.Reserve(ctx, user, cost)
	if err != nil {
		return ctx, nil, err
	}
	return r.Acquire(ctx)
}

// Reservation reserves only the user's turn. It can be held while waiting for
// a bot-specific lock without occupying a scarce process slot.
type Reservation struct {
	budget *Budget
	user   string
	start  time.Time
	used   atomic.Bool
}

// Reserve records the user's cost and prevents another operation by that user.
// The caller must acquire the process slot or cancel the reservation.
func (b *Budget) Reserve(ctx context.Context, user string, cost int) (*Reservation, error) {
	start := b.now()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := b.reserve(user, cost); err != nil {
		b.reject(ctx, err, start)
		return nil, err
	}
	return &Reservation{budget: b, user: user, start: start}, nil
}

// Cancel releases a reservation that never acquired a process slot. Once
// Acquire takes ownership, the returned lease alone controls release.
func (r *Reservation) Cancel() {
	if r.used.CompareAndSwap(false, true) {
		r.budget.clear(r.user)
	}
}

// Acquire transfers this reservation to a process lease or frees the user's
// reservation on failure. It may only be called once.
func (r *Reservation) Acquire(ctx context.Context) (context.Context, func(), error) {
	if !r.used.CompareAndSwap(false, true) {
		return ctx, nil, ErrUserBusy
	}
	b := r.budget
	if err := b.wait(ctx); err != nil {
		b.clear(r.user)
		b.reject(ctx, err, r.start)
		return ctx, nil, err
	}

	l := &lease{finish: func() {
		<-b.slots
		b.clear(r.user)
		b.log.DebugContext(ctx, "media released", "duration_ms", b.now().Sub(r.start).Milliseconds())
	}}
	b.log.DebugContext(ctx, "media admitted", "wait_ms", b.now().Sub(r.start).Milliseconds())
	return context.WithValue(ctx, leaseKey{}, l), sync.OnceFunc(l.release), nil
}

func (b *Budget) reserve(user string, cost int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	for key, a := range b.users {
		if !a.active && now.Sub(a.seen) >= userTTL {
			delete(b.users, key)
		}
	}
	a := b.users[user]
	if a == nil {
		if len(b.users) >= userCap {
			return ErrBusy
		}
		a = &account{credit: burst, refilled: now}
		b.users[user] = a
	}
	if a.active {
		return ErrUserBusy
	}
	if steps := int(now.Sub(a.refilled) / refill); steps > 0 {
		a.credit = min(burst, a.credit+steps)
		a.refilled = a.refilled.Add(time.Duration(steps) * refill)
	}
	a.seen = now
	if cost < Single || cost > Batch {
		return ErrRate // no wait makes such an operation affordable
	}
	if missing := cost - a.credit; missing > 0 {
		return &RateError{RetryAfter: time.Duration(missing)*refill - now.Sub(a.refilled)}
	}
	a.active = true
	a.credit -= cost
	return nil
}

func (b *Budget) wait(ctx context.Context) error {
	select {
	case b.slots <- struct{}{}:
		return b.check(ctx)
	default:
	}
	select {
	case b.queue <- struct{}{}:
		defer func() { <-b.queue }()
	default:
		return ErrBusy
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, queueWait)
	defer cancel()
	select {
	case b.slots <- struct{}{}:
		return b.check(ctx)
	case <-ctx.Done():
		if parent.Err() != nil {
			return parent.Err()
		}
		return ErrBusy
	}
}

func (b *Budget) check(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		<-b.slots
		return err
	}
	return nil
}

func (b *Budget) clear(user string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	a := b.users[user]
	a.active = false
	a.seen = b.now()
}

func (b *Budget) reject(ctx context.Context, err error, start time.Time) {
	reason := "cancelled"
	switch {
	case errors.Is(err, ErrBusy):
		reason = "capacity"
	case errors.Is(err, ErrUserBusy):
		reason = "user_busy"
	case errors.Is(err, ErrRate):
		reason = "rate"
	}
	b.log.DebugContext(ctx, "media rejected", "reason", reason, "wait_ms", b.now().Sub(start).Milliseconds())
}
