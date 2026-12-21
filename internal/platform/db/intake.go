package db

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	intakeLockTimeout  = 5 * time.Second
	intakeCloseTimeout = 5 * time.Second
	// intakeCloseMinTimeout lets the goodbye reach the server when the
	// caller's budget is spent; pgx closes the socket either way.
	intakeCloseMinTimeout = 100 * time.Millisecond
	intakePingEvery       = 5 * time.Second
	intakePingTimeout     = 2 * time.Second
)

// IntakeLock is a PostgreSQL session advisory lock that lets one process take
// Telegram updates for a bot in an environment. The session is one pooled
// connection kept out of circulation while the lock is held, so a process uses
// at most one connection for it. A session lock needs a direct connection: a
// transaction-mode pooler in between would hand the session to others.
type IntakeLock struct {
	pool *pgxpool.Pool
	key  int64

	mu   sync.Mutex
	held *intakeSession
}

// NewIntakeLock builds the intake lock of bot in env. Different bots and
// environments get different keys and never block each other.
func NewIntakeLock(pool *pgxpool.Pool, bot, env string) *IntakeLock {
	return &IntakeLock{pool: pool, key: intakeKey(bot, env)}
}

// intakeKey hashes the lock name into the bigint key space of advisory locks.
// The prefix keeps it apart from any other lock named after the bot.
func intakeKey(bot, env string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte("intake:" + bot + ":" + env)) // hash.Hash.Write never returns an error
	return int64(h.Sum64())                             // wraps around: any bigint is a valid key
}

// TryAcquire takes the lock without waiting; ok is false while another process
// holds it. lost is closed when a ping of the session fails: the lock is then
// no longer guaranteed, and the session is closed so it surely drops it.
func (l *IntakeLock) TryAcquire(ctx context.Context) (lost <-chan struct{}, ok bool, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.held != nil {
		return nil, false, errors.New("intake lock: already held by this process")
	}
	ctx, cancel := context.WithTimeout(ctx, intakeLockTimeout)
	defer cancel()
	conn, err := l.pool.Acquire(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("intake lock: acquire connection: %w", err)
	}
	if err := conn.QueryRow(ctx, `select pg_try_advisory_lock($1)`, l.key).Scan(&ok); err != nil {
		// The server may have granted the lock before the error surfaced.
		return nil, false, errors.Join(fmt.Errorf("intake lock: try: %w", err), closeSession(ctx, conn))
	}
	if !ok {
		conn.Release()
		return nil, false, nil
	}
	l.held = superviseSession(ctx, conn)
	return l.held.lost, true, nil
}

// Release unlocks and closes the session; without a held lock it does nothing.
func (l *IntakeLock) Release(ctx context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.held
	if s == nil {
		return nil
	}
	l.held = nil
	// The connection serves one caller at a time: stop the supervisor first.
	// A ping in flight is cancelled with it, so the wait is short unless the
	// supervisor is closing a lost session itself.
	s.stop()
	select {
	case <-s.stopped:
	case <-ctx.Done():
		go s.closeWhenStopped(ctx)
		return fmt.Errorf("intake lock: wait for supervisor: %w", ctx.Err())
	}
	if s.closed {
		return nil
	}
	if s.conn.Conn().IsClosed() {
		// The cancelled ping closed the socket, and the session with it.
		return closeSession(ctx, s.conn)
	}
	ctx, cancel := context.WithTimeout(ctx, intakeLockTimeout)
	defer cancel()
	// Unlocking hands the lock over at once; closing the session afterwards
	// drops it even when the unlock never reached the server.
	var unlockErr error
	if _, err := s.conn.Exec(ctx, `select pg_advisory_unlock($1)`, l.key); err != nil {
		unlockErr = fmt.Errorf("intake lock: unlock: %w", err)
	}
	return errors.Join(unlockErr, closeSession(ctx, s.conn))
}

// intakeSession is the connection that holds the lock and its supervisor.
type intakeSession struct {
	conn    *pgxpool.Conn
	lost    chan struct{}
	stop    context.CancelFunc
	stopped chan struct{}
	closed  bool // set by the supervisor before stopped closes
}

// closeWhenStopped ends the session for a Release that ran out of time
// waiting for the supervisor, so the lock never outlives Release for long.
func (s *intakeSession) closeWhenStopped(ctx context.Context) {
	<-s.stopped
	if s.closed {
		return
	}
	_ = closeSession(ctx, s.conn) // pgx closes the socket even when Close fails, and Release has already returned
}

func superviseSession(ctx context.Context, conn *pgxpool.Conn) *intakeSession {
	// The lock outlives the call that took it: only Release or a failed
	// ping ends the supervision.
	ctx, stop := context.WithCancel(context.WithoutCancel(ctx))
	s := &intakeSession{conn: conn, lost: make(chan struct{}), stop: stop, stopped: make(chan struct{})}
	go s.supervise(ctx)
	return s
}

// supervise pings the session; a failed ping means the lock may be gone.
func (s *intakeSession) supervise(ctx context.Context) {
	defer close(s.stopped)
	ticker := time.NewTicker(intakePingEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		pingCtx, cancel := context.WithTimeout(ctx, intakePingTimeout)
		err := s.conn.Ping(pingCtx)
		cancel()
		if err == nil {
			continue
		}
		if ctx.Err() != nil {
			return // Release interrupted the ping and closes the session itself
		}
		close(s.lost)
		s.closed = true
		// Nobody else can run on this connection now; closing it ends the
		// session on the server, if it still exists, and the lock with it.
		// A Release stopping the supervisor meanwhile must not cut the close
		// short, so it gets the full budget.
		_ = closeSession(context.WithoutCancel(ctx), s.conn) // pgx closes the socket even when Close fails, so the session ends regardless
		return
	}
}

// closeSession takes conn out of the pool and closes it, which ends the
// session and every session lock with it.
func closeSession(ctx context.Context, conn *pgxpool.Conn) error {
	// The close must happen even when the caller has given up waiting.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeBudget(ctx))
	defer cancel()
	raw := conn.Hijack()
	err := raw.Close(ctx)
	// After a cancelled query pgx closes the socket in the background and first
	// waits up to 15 s for the server to hang up. On a stalled network the
	// server never does, so the lock would outlive Release by that long. Closing
	// the socket here ends the session on the server at once; the second close
	// is a no-op for pgx.
	_ = raw.PgConn().Conn().Close() // the error only says pgx has already closed it
	if err != nil {
		return fmt.Errorf("intake lock: close session: %w", err)
	}
	return nil
}

// closeBudget is what remains of ctx for closing a session, kept within
// [intakeCloseMinTimeout, intakeCloseTimeout].
func closeBudget(ctx context.Context) time.Duration {
	if ctx.Err() != nil {
		return intakeCloseMinTimeout
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		return intakeCloseTimeout
	}
	return min(max(time.Until(deadline), intakeCloseMinTimeout), intakeCloseTimeout)
}
