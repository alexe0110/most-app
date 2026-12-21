package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// CloudLocks owns bounded, dedicated sessions. Holding one never takes a
// connection away from the application pool, even during nested cloud work.
type CloudLocks struct {
	config *pgx.ConnConfig
	slots  chan struct{}
}

// NewCloudLocks builds a locker that holds each lock on its own dedicated connection.
func NewCloudLocks(pool *pgxpool.Pool) *CloudLocks {
	return &CloudLocks{config: pool.Config().ConnConfig.Copy(), slots: make(chan struct{}, 16)}
}

type cloudSessionKey struct{}
type cloudSession struct {
	conn *pgx.Conn
	mu   sync.Mutex
	lost bool
}

// Acquire takes the advisory lock for key, failing fast with ErrCloudBusy when it is held.
// The returned context is bound to the lock session; release must be called.
func (l *CloudLocks) Acquire(ctx context.Context, key string) (context.Context, func(), error) {
	return l.acquire(ctx, key, 0)
}

// AcquireWait gives short-lived user actions and notices a bounded chance to
// acquire ownership without forcing the caller to start from the beginning.
func (l *CloudLocks) AcquireWait(ctx context.Context, key string, wait time.Duration) (context.Context, func(), error) {
	return l.acquire(ctx, key, wait)
}

func (l *CloudLocks) acquire(ctx context.Context, key string, wait time.Duration) (context.Context, func(), error) {
	acquireCtx, cancel := context.WithTimeout(ctx, max(wait, 5*time.Second))
	defer cancel()
	if wait == 0 {
		select {
		case l.slots <- struct{}{}:
		default:
			return ctx, nil, docsbot.ErrCloudBusy
		}
	} else {
		select {
		case l.slots <- struct{}{}:
		case <-acquireCtx.Done():
			return ctx, nil, docsbot.ErrCloudBusy
		}
	}
	conn, err := pgx.ConnectConfig(acquireCtx, l.config.Copy())
	if err != nil {
		<-l.slots
		return ctx, nil, fmt.Errorf("connect cloud lock: %w", err)
	}
	closeConn := func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		// Closing the dedicated connection releases every session lock even
		// if a query was canceled. Never return an uncertain session to a pool.
		_ = conn.Close(closeCtx) // pgx closes the underlying socket on error.
		<-l.slots
	}
	if err := waitAdvisoryLock(acquireCtx, New(conn), cloudLockKey(key), wait > 0); err != nil {
		closeConn()
		return ctx, nil, err
	}
	session := &cloudSession{conn: conn}
	workCtx, stop := context.WithCancel(context.WithValue(ctx, cloudSessionKey{}, session))
	done := make(chan struct{})
	go session.watch(workCtx, stop, done)
	return workCtx, func() {
		stop()
		<-done
		session.mu.Lock()
		defer session.mu.Unlock()
		closeConn()
	}, nil
}

// cloudLockKey maps a lock name to its advisory lock key.
func cloudLockKey(key string) int64 {
	hash := sha256.Sum256([]byte("most:cloud:" + key))
	return int64(binary.BigEndian.Uint64(hash[:8]))
}

// TryOwnerSlot takes one of the user's slots fleet-wide owner locks, without
// waiting, on the session that Acquire bound to ctx. The lock is never released
// by itself: closing that session (the release returned by Acquire, or Postgres
// dropping a dead worker's connection) frees it together with the document lock.
// ok is false while all of the user's slots are held by other sessions.
func (l *CloudLocks) TryOwnerSlot(ctx context.Context, user docsbot.UserID, slots int) (bool, error) {
	session, ok := ctx.Value(cloudSessionKey{}).(*cloudSession)
	if !ok {
		return false, errors.New("owner slot: no cloud lock session in context")
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.lost {
		return false, errors.New("owner slot: cloud lock session lost")
	}
	q := New(session.conn)
	for k := range slots {
		won, err := q.TryCloudLock(ctx, cloudLockKey(fmt.Sprintf("owner:%s:%d", user, k)))
		if err != nil {
			return false, fmt.Errorf("try owner slot: %w", err)
		}
		if won {
			return true, nil
		}
	}
	return false, nil
}

func waitAdvisoryLock(ctx context.Context, q *Queries, key int64, wait bool) error {
	for {
		won, err := q.TryCloudLock(ctx, key)
		if err != nil {
			return fmt.Errorf("acquire cloud lock: %w", err)
		}
		if won {
			return nil
		}
		if !wait {
			return docsbot.ErrCloudBusy
		}
		timer := time.NewTimer(200 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return docsbot.ErrCloudBusy
		case <-timer.C:
		}
	}
}

func (s *cloudSession) watch(ctx context.Context, stop context.CancelFunc, done chan<- struct{}) {
	defer close(done)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.mu.Lock()
			pingCtx, cancel := context.WithTimeout(ctx, time.Second)
			err := s.conn.Ping(pingCtx)
			cancel()
			if err != nil {
				s.lost = true
			}
			s.mu.Unlock()
			if err != nil {
				stop()
				return
			}
		}
	}
}

// LockCloudWork serializes cloud operations on one document across processes.
func (r *Documents) LockCloudWork(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID) (context.Context, func(), error) {
	return r.locks.Acquire(ctx, "document:"+string(user)+":"+string(id))
}
