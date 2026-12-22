package tg

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"
)

// fakeCoordinator stands for the database: at most one of its locks is held.
type fakeCoordinator struct {
	mu     sync.Mutex
	holder *fakeIntakeLock
}

type fakeIntakeLock struct {
	c           *fakeCoordinator
	lost        chan struct{}
	tries       int
	releases    int
	tryErrs     int // TryAcquire calls left that fail
	releaseErrs int // Release calls left that fail after giving the lock up
}

func (c *fakeCoordinator) newLock() *fakeIntakeLock { return &fakeIntakeLock{c: c} }

func (c *fakeCoordinator) owner() *fakeIntakeLock {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.holder
}

// lose drops the lock the way an ended session does: only lost tells the holder.
func (c *fakeCoordinator) lose() {
	c.mu.Lock()
	defer c.mu.Unlock()
	close(c.holder.lost)
	c.holder = nil
}

func (l *fakeIntakeLock) TryAcquire(context.Context) (<-chan struct{}, bool, error) {
	l.c.mu.Lock()
	defer l.c.mu.Unlock()
	l.tries++
	if l.tryErrs > 0 {
		l.tryErrs--
		return nil, false, errors.New("database unavailable")
	}
	if l.c.holder != nil {
		return nil, false, nil
	}
	l.c.holder = l
	l.lost = make(chan struct{})
	return l.lost, true, nil
}

func (l *fakeIntakeLock) Release(context.Context) error {
	l.c.mu.Lock()
	defer l.c.mu.Unlock()
	if l.c.holder == l {
		l.c.holder = nil
	}
	l.releases++
	if l.releaseErrs > 0 {
		l.releaseErrs--
		return errors.New("database unavailable")
	}
	return nil
}

func (l *fakeIntakeLock) releaseCount() int {
	l.c.mu.Lock()
	defer l.c.mu.Unlock()
	return l.releases
}

func (l *fakeIntakeLock) tryCount() int {
	l.c.mu.Lock()
	defer l.c.mu.Unlock()
	return l.tries
}

// pollers records which processes are taking updates.
type pollers struct {
	mu        sync.Mutex
	active    map[int]bool
	starts    int
	maxActive int
}

func (p *pollers) start(id int) func(context.Context) <-chan struct{} {
	return func(lease context.Context) <-chan struct{} {
		p.mu.Lock()
		p.active[id] = true
		p.starts++
		p.maxActive = max(p.maxActive, len(p.active))
		p.mu.Unlock()
		done := make(chan struct{})
		go func() {
			<-lease.Done()
			p.mu.Lock()
			delete(p.active, id)
			p.mu.Unlock()
			close(done)
		}()
		return done
	}
}

func (p *pollers) snapshot() (active, starts, maxActive int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.active), p.starts, p.maxActive
}

func TestIntakeGuardOnePollerAcrossLoss(t *testing.T) {
	tests := []struct {
		name        string
		instances   int
		tryErrs     int // TryAcquire calls failing before the first success
		releaseErrs int // Release calls failing after giving the lock up
		wantLog     string
	}{
		{"one process reacquires", 1, 0, 0, ""},
		{"two processes, one poller", 2, 0, 0, ""},
		{"acquire error is logged and retried with backoff", 1, 2, 0, "acquire intake lock"},
		{"release error after a loss still reacquires", 1, 0, 1, "release intake lock"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				coord := &fakeCoordinator{}
				p := &pollers{active: map[int]bool{}}
				var logs bytes.Buffer
				log := slog.New(slog.NewJSONHandler(&logs, nil))
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				locks := make([]*fakeIntakeLock, tt.instances)
				guards := make([]*intakeGuard, tt.instances)
				dones := make([]<-chan struct{}, tt.instances)
				for i := range tt.instances {
					locks[i] = coord.newLock()
					locks[i].tryErrs, locks[i].releaseErrs = tt.tryErrs, tt.releaseErrs
					guards[i] = newIntakeGuard(locks[i], log)
					dones[i] = guards[i].run(ctx, p.start(i))
				}
				synctest.Wait()
				tries := 0
				for _, l := range locks {
					tries += l.tryCount()
				}
				require.Equal(t, tt.instances, tries, "every process tries once, then waits out a backoff")
				time.Sleep(acquireRetryMax)
				synctest.Wait()
				active, starts, _ := p.snapshot()
				require.Equal(t, 1, active, "simultaneous starts: exactly one process polls")
				require.Equal(t, 1, starts)
				first := coord.owner()

				coord.lose()
				time.Sleep(acquireRetryMax)
				synctest.Wait()
				active, starts, maxActive := p.snapshot()
				require.Equal(t, 1, active, "after a loss exactly one process polls again")
				require.Equal(t, 2, starts)
				require.Equal(t, 1, maxActive, "never two pollers at once")
				require.Equal(t, 1, first.releaseCount(), "the lost session is closed before the next attempt")

				owner := coord.owner()
				cancel()
				for _, done := range dones {
					<-done
				}
				active, _, _ = p.snapshot()
				require.Zero(t, active)
				require.Same(t, owner, coord.owner(), "the lock outlives intake until the drain ends")
				for _, g := range guards {
					require.NoError(t, g.release(t.Context()))
				}
				require.Nil(t, coord.owner())
				require.Contains(t, logs.String(), tt.wantLog)
			})
		})
	}
}

func TestIntakeGuardStopsWhileStandingBy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		coord := &fakeCoordinator{}
		other := coord.newLock()
		_, ok, err := other.TryAcquire(t.Context())
		require.NoError(t, err)
		require.True(t, ok)
		lock := coord.newLock()
		g := newIntakeGuard(lock, discardLog())
		p := &pollers{active: map[int]bool{}}
		ctx, cancel := context.WithCancel(t.Context())
		done := g.run(ctx, p.start(0))
		time.Sleep(3 * acquireRetryMax)
		synctest.Wait()
		cancel()
		<-done
		_, starts, _ := p.snapshot()
		require.Zero(t, starts)
		require.NoError(t, g.release(t.Context()))
		require.Zero(t, lock.releaseCount(), "nothing to release without the lock")
		require.Same(t, other, coord.owner())
	})
}

func TestIntakeGuardGivesBackLockAcquiredAfterRelease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		coord := &fakeCoordinator{}
		lock := coord.newLock()
		g := newIntakeGuard(lock, discardLog())
		require.NoError(t, g.release(t.Context()))
		p := &pollers{active: map[int]bool{}}

		<-g.run(t.Context(), p.start(0))

		_, starts, _ := p.snapshot()
		require.Zero(t, starts, "no intake after shutdown released")
		require.Equal(t, 1, lock.releaseCount(), "the late lock is given back")
		require.Nil(t, coord.owner())
	})
}

func TestIntakeGuardKeepsLockWhenCancelledDuringAcquire(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		coord := &fakeCoordinator{}
		lock := coord.newLock()
		g := newIntakeGuard(lock, discardLog())
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		p := &pollers{active: map[int]bool{}}

		<-g.run(ctx, p.start(0))

		_, starts, _ := p.snapshot()
		require.Zero(t, starts)
		require.Same(t, lock, coord.owner(), "release after the drain gives it back")
		require.NoError(t, g.release(t.Context()))
		require.Nil(t, coord.owner())
	})
}

func TestOwnedWebhook(t *testing.T) {
	tests := []struct {
		name        string
		owner       bool
		lostLease   bool
		wantStatus  int
		wantPending int
	}{
		{"standby", false, false, http.StatusServiceUnavailable, 0},
		{"owner", true, false, http.StatusOK, 1},
		{"lease cancelled after loss", true, true, http.StatusServiceUnavailable, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := &Bot{cfg: Config{Mode: ModeWebhook, WebhookSecret: testWebhookSecret}, log: discardLog()}
			g := newIntakeGuard((&fakeCoordinator{}).newLock(), discardLog())
			inbox := newUpdateInbox()
			if tt.owner {
				lease, cancel := context.WithCancel(t.Context())
				defer cancel()
				g.setOwner(lease.Done(), inbox)
				if tt.lostLease {
					cancel()
				}
			}
			srv := b.server(t.Context(), ServerConfig{}, inbox, g)

			rec := httptest.NewRecorder()
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, webhookPath, strings.NewReader(`{"update_id":1}`))
			req.Header.Set("X-Telegram-Bot-Api-Secret-Token", testWebhookSecret)
			srv.Handler.ServeHTTP(rec, req)
			require.Equal(t, tt.wantStatus, rec.Code)
			require.Len(t, inbox.items, tt.wantPending)

			rec = httptest.NewRecorder()
			srv.Handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/readyz", nil))
			require.Equal(t, http.StatusOK, rec.Code, "readiness does not wait for the intake lock")
		})
	}
}

func TestWithLeaseEndsWithLeaseOrParent(t *testing.T) {
	tests := []struct {
		name          string
		leaseOver     bool // the lease ended before the request came
		loseLease     bool // the lease ends while the request is handled
		cancelParent  bool
		wantCancelled bool
	}{
		{"live lease", false, false, false, false},
		{"lease already over", true, false, false, true},
		{"lease lost during the request", false, true, false, true},
		{"intake stopped", false, false, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				parent, cancelParent := context.WithCancel(t.Context())
				defer cancelParent()
				lease := make(chan struct{})
				if tt.leaseOver {
					close(lease)
				}
				ctx, cancel := withLease(parent, lease)
				defer cancel()
				if tt.leaseOver {
					require.Error(t, ctx.Err(), "an ended lease cancels at once")
				}
				if tt.loseLease {
					close(lease)
				}
				if tt.cancelParent {
					cancelParent()
				}
				synctest.Wait()
				require.Equal(t, tt.wantCancelled, ctx.Err() != nil)
			})
		})
	}
}

func TestServeReleasesIntakeLockAfterDrain(t *testing.T) {
	b := runtimeBot(t, func(w http.ResponseWriter, _ *http.Request) {
		if _, err := io.WriteString(w, `{"ok":true,"result":true}`); err != nil {
			t.Error(err)
		}
	}, discardLog())
	started := make(chan struct{})
	release := make(chan struct{})
	albumStarted := make(chan struct{})
	finishAlbum := make(chan struct{})
	releaseAlbum := sync.OnceFunc(func() { close(finishAlbum) })
	t.Cleanup(releaseAlbum)
	releaseHandler := sync.OnceFunc(func() { close(release) })
	t.Cleanup(releaseHandler)
	b.Client().RegisterHandlerMatchFunc(func(u *models.Update) bool { return u.Message != nil }, func(context.Context, *bot.Bot, *models.Update) {
		close(started)
		<-release
		b.AfterFunc(0, func() {
			close(albumStarted)
			<-finishAlbum
		})
	})
	coord := &fakeCoordinator{}
	lock := coord.newLock()
	l := bindTestListener(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	finished := make(chan error, 1)
	go func() { finished <- b.serve(ctx, ServerConfig{Intake: lock}, l) }()

	const update = `{"update_id":1,"message":{"chat":{"id":1,"type":"private"},"text":"hi"}}`
	// Until the guard takes the lock the webhook answers 503 and Telegram would retry.
	require.Eventually(t, func() bool {
		status, err := webhookStatus(t.Context(), l.Addr(), update)
		return err == nil && status == http.StatusOK
	}, 5*time.Second, 10*time.Millisecond)
	waitSignal(t, started)

	cancel()
	waitSignal(t, l.closed)
	successor := coord.newLock()
	_, ok, err := successor.TryAcquire(t.Context())
	require.NoError(t, err)
	require.False(t, ok, "a successor must not take updates while accepted ones are handled")
	require.Zero(t, lock.releaseCount())

	releaseHandler()
	waitSignal(t, albumStarted)
	require.Zero(t, lock.releaseCount(), "the album callback is still running")
	releaseAlbum()
	select {
	case err := <-finished:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for shutdown")
	}
	require.Equal(t, 1, lock.releaseCount())
	_, ok, err = successor.TryAcquire(t.Context())
	require.NoError(t, err)
	require.True(t, ok, "the lock is free once the drain has ended")
}

// webhookStatus posts one update the way Telegram does and returns the status.
func webhookStatus(ctx context.Context, addr net.Addr, body string) (int, error) {
	client := &http.Client{Timeout: 3 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+addr.String()+webhookPath, strings.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("X-Telegram-Bot-Api-Secret-Token", testWebhookSecret)
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	return resp.StatusCode, resp.Body.Close()
}

func TestIntakeDrainsAlbumsBeforeReacquiring(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		coord := &fakeCoordinator{}
		a, other := coord.newLock(), coord.newLock()
		guard := newIntakeGuard(a, discardLog())
		b, err := New(Config{Token: testToken, Mode: ModeWebhook}, &fakeUsers{}, discardLog())
		require.NoError(t, err)
		resets := 0
		b.OnIntakeStart(func() { resets++ })
		done := b.startIntake(ctx, t.Context(), nil, guard)
		synctest.Wait()
		_, first := guard.owner()
		require.NotNil(t, first)
		stop := b.AfterFunc(time.Second, func() { t.Error("replaced timer ran") })
		require.True(t, stop())
		finished := false
		b.AfterFunc(time.Second, func() { finished = true })
		coord.lose()
		synctest.Wait()
		_, ok, err := other.TryAcquire(ctx)
		require.NoError(t, err)
		require.True(t, ok)
		require.Equal(t, 1, resets)
		time.Sleep(time.Second)
		synctest.Wait()
		require.True(t, finished)
		require.NoError(t, other.Release(ctx))
		time.Sleep(acquireRetryMax)
		synctest.Wait()
		_, second := guard.owner()
		require.NotNil(t, second)
		require.NotSame(t, first, second)
		require.Equal(t, 2, resets)
		require.False(t, first.submit(ctx, ctx, &models.Update{}))
		cancel()
		<-done
		require.NoError(t, guard.release(t.Context()))
	})
}

func TestAfterFuncSurvivesPanic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out strings.Builder
		b := &Bot{log: slog.New(slog.NewTextHandler(&out, nil))}
		b.AfterFunc(time.Second, func() { panic("boom") })
		b.albums.Wait() // the drain does not hang on it
		require.Contains(t, out.String(), "panic in telegram timer")
	})
}
