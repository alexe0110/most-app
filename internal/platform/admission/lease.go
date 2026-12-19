package admission

import (
	"context"
	"sync"
)

type leaseKey struct{}

type lease struct {
	mu       sync.Mutex
	released bool
	working  bool
	finish   func()
}

func (l *lease) release() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.released = true
	if !l.working {
		l.finish()
	}
}

// Worker retains an admitted operation while a converter goroutine still owns
// its inputs. A nil release with nil error means no enclosing admission.
func Worker(ctx context.Context) (func(), error) {
	l, _ := ctx.Value(leaseKey{}).(*lease)
	if l == nil {
		return nil, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.released || l.working {
		return nil, ErrBusy
	}
	l.working = true
	return sync.OnceFunc(func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.working = false
		if l.released {
			l.finish()
		}
	}), nil
}

// Held reports whether the operation owns an unreleased process lease.
func Held(ctx context.Context) bool {
	l, _ := ctx.Value(leaseKey{}).(*lease)
	if l == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return !l.released
}
