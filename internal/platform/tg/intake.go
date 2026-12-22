package tg

import (
	"context"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"sync"
	"time"
)

// IntakeLock grants one process the right to take Telegram updates for one bot
// in one environment, so overlapping deploy replicas never poll or accept
// webhooks at the same time. An implementation holds at most one lock.
type IntakeLock interface {
	// TryAcquire takes the lock without waiting; ok is false while another
	// process holds it. lost is closed once the lock is no longer guaranteed.
	TryAcquire(ctx context.Context) (lost <-chan struct{}, ok bool, err error)
	// Release gives the lock up; without a held lock it does nothing.
	Release(ctx context.Context) error
}

const (
	acquireRetryBase = 500 * time.Millisecond
	acquireRetryMax  = 5 * time.Second
	// lateReleaseTimeout bounds giving back a lock acquired after shutdown
	// already released, when no shutdown budget is left to borrow.
	lateReleaseTimeout = 5 * time.Second
)

// intakeGuard runs intake only while this process holds the IntakeLock. The
// lock outlives intake on shutdown: release gives it up after the drain, so a
// successor cannot take updates while accepted ones are still being handled.
type intakeGuard struct {
	lock IntakeLock
	log  *slog.Logger

	mu     sync.Mutex
	inbox  *updateInbox
	lease  <-chan struct{} // closes when the current lease ends; nil when not the owner
	held   bool
	closed bool // release ran; a lock acquired after it is given back at once
}

func newIntakeGuard(lock IntakeLock, log *slog.Logger) *intakeGuard {
	if lock == nil {
		return nil
	}
	return &intakeGuard{lock: lock, log: log}
}

// owner returns a channel that closes when the current lease ends, or nil
// while another process owns intake.
func (g *intakeGuard) owner() (<-chan struct{}, *updateInbox) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.lease, g.inbox
}

func (g *intakeGuard) setOwner(lease <-chan struct{}, inbox *updateInbox) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.lease, g.inbox = lease, inbox
}

func (g *intakeGuard) clearOwner() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.lease, g.inbox = nil, nil
}

// run acquires the lock, runs start under it until the lock is lost or ctx
// ends, and acquires again after a loss. The returned channel closes once
// intake has stopped for good.
func (g *intakeGuard) run(ctx context.Context, start func(context.Context) <-chan struct{}) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			lost, ok := g.acquire(ctx)
			if !ok || !g.serve(ctx, lost, start) {
				return
			}
		}
	}()
	return done
}

// acquire retries TryAcquire with jittered backoff until it succeeds or ctx ends.
func (g *intakeGuard) acquire(ctx context.Context) (<-chan struct{}, bool) {
	var delay time.Duration
	standby := false
	for {
		lost, ok, err := g.lock.TryAcquire(ctx)
		switch {
		case ok:
			// Hold even when ctx has ended: release gives it back after the drain.
			if !g.hold(ctx) || ctx.Err() != nil {
				return nil, false
			}
			return lost, true
		case ctx.Err() != nil:
			return nil, false
		case err != nil:
			g.log.ErrorContext(ctx, "acquire intake lock", "err", err)
		case !standby:
			standby = true
			g.log.InfoContext(ctx, "intake lock held by another process, standing by")
		}
		delay = min(max(2*delay, acquireRetryBase), acquireRetryMax)
		// Jitter keeps replicas that lost the lock together from retrying in step.
		wait := delay/2 + rand.N(delay/2+1)
		select {
		case <-ctx.Done():
			return nil, false
		case <-time.After(wait):
		}
	}
}

// hold records a freshly acquired lock; it reports false, giving the lock back,
// when shutdown has already released.
func (g *intakeGuard) hold(ctx context.Context) bool {
	g.mu.Lock()
	closed := g.closed
	g.held = !closed
	g.mu.Unlock()
	if !closed {
		g.log.InfoContext(ctx, "intake lock acquired")
		return true
	}
	// Shutdown no longer waits for this lock, so it has no budget to lend.
	releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), lateReleaseTimeout)
	defer cancel()
	if err := g.lock.Release(releaseCtx); err != nil {
		g.log.ErrorContext(ctx, "release intake lock", "err", err)
	}
	return false
}

// serve runs intake under one lease and reports whether to acquire again.
func (g *intakeGuard) serve(ctx context.Context, lost <-chan struct{}, start func(context.Context) <-chan struct{}) bool {
	lease, cancel := context.WithCancel(ctx)
	defer cancel()
	stopped := start(lease)
	select {
	case <-lost:
	case <-ctx.Done():
	}
	g.clearOwner()
	cancel()
	<-stopped
	if ctx.Err() != nil {
		return false
	}
	g.log.InfoContext(ctx, "intake lock lost")
	// The lock may already be gone on the server; releasing still ends the
	// local session so that nothing of it lingers before the next attempt.
	if err := g.giveUp(ctx, false); err != nil {
		g.log.ErrorContext(ctx, "release intake lock", "err", err)
	}
	return true
}

// release gives the lock up for good; shutdown calls it after the drain.
func (g *intakeGuard) release(ctx context.Context) error {
	return g.giveUp(ctx, true)
}

func (g *intakeGuard) giveUp(ctx context.Context, closing bool) error {
	g.mu.Lock()
	held := g.held
	g.held = false
	g.closed = g.closed || closing
	g.mu.Unlock()
	if !held {
		return nil
	}
	if err := g.lock.Release(ctx); err != nil {
		return fmt.Errorf("release intake lock: %w", err)
	}
	g.log.InfoContext(ctx, "intake lock released")
	return nil
}

// ownedWebhook answers 503 while another process owns intake, so Telegram
// retries the update until the owner takes it.
func (b *Bot) ownedWebhook(intakeCtx context.Context, g *intakeGuard) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		lease, inbox := g.owner()
		if lease == nil {
			http.Error(w, "update intake unavailable", http.StatusServiceUnavailable)
			return
		}
		ctx, cancel := withLease(intakeCtx, lease)
		defer cancel()
		b.receiveWebhook(ctx, inbox)(w, r)
	}
}

// withLease derives an intake context from ctx that is also cancelled once
// lease closes, so an update is not accepted after the lock is lost.
func withLease(ctx context.Context, lease <-chan struct{}) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	select {
	case <-lease:
		// Cancel at once rather than racing the goroutine below.
		cancel()
		return ctx, cancel
	default:
	}
	go func() {
		select {
		case <-lease:
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, cancel
}

// Each lease has its own queue so a slow webhook cannot cross a handover.
func (b *Bot) startIntake(ctx, work context.Context, inbox *updateInbox, guard *intakeGuard) <-chan struct{} {
	if guard == nil {
		return b.runLease(ctx, work, inbox)
	}
	return guard.run(ctx, func(lease context.Context) <-chan struct{} {
		if b.resetDialogs != nil {
			b.resetDialogs()
		}
		q := newUpdateInbox()
		guard.setOwner(lease.Done(), q)
		return b.runLease(lease, work, q)
	})
}

type workContextKey struct{}

// AlbumContext outlives the individual update but respects forced shutdown.
func AlbumContext(ctx context.Context) context.Context {
	if work, ok := ctx.Value(workContextKey{}).(context.Context); ok {
		return work
	}
	return context.WithoutCancel(ctx)
}

func (b *Bot) runLease(lease, work context.Context, inbox *updateInbox) <-chan struct{} {
	done := make(chan struct{})
	updates := inbox.start(context.WithValue(work, workContextKey{}, work), b.api.ProcessUpdate)
	poll := b.startPolling(lease, inbox)
	go func() {
		defer close(done)
		<-lease.Done()
		inbox.close()
		<-poll
		<-updates
		// Only update handlers arm timers. Once they return no new Add can race Wait.
		b.albums.Wait()
	}()
	return done
}

// OnIntakeStart registers the adapter's dialogue reset before publishing each lease.
func (b *Bot) OnIntakeStart(reset func()) { b.resetDialogs = reset }

// AfterFunc tracks album timers through cancellation and callback completion. A
// panic in f is logged, as in a handler: f runs outside the handlers' middleware.
func (b *Bot) AfterFunc(delay time.Duration, f func()) func() bool {
	b.albums.Add(1)
	timer := time.AfterFunc(delay, func() {
		defer b.albums.Done()
		defer func() {
			if r := recover(); r != nil {
				b.log.Error("panic in telegram timer", "recover", r)
			}
		}()
		f()
	})
	return func() bool {
		if !timer.Stop() {
			return false
		}
		b.albums.Done()
		return true
	}
}
