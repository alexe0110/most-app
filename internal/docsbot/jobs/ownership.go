package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/alexe0110/most-app/internal/docsbot"
)

type cloudLocker interface {
	LockCloudWork(context.Context, docsbot.UserID, docsbot.DocumentID) (context.Context, func(), error)
}

// ownerSlots holds an owner's fleet-wide cloud slots. Implemented by
// postgres.CloudLocks on the session that LockCloudWork bound to ctx, so a
// slot lives exactly as long as the document lock.
type ownerSlots interface {
	TryOwnerSlot(ctx context.Context, user docsbot.UserID, slots int) (bool, error)
}

// ownerRetry is the base delay before a job refused an owner slot is tried
// again; up to as much again is added at random so the refused jobs of one
// owner do not return in step.
const ownerRetry = 5 * time.Second

// OwnerGate caps how many cloud jobs of one owner run at once. Across the fleet
// the cap is a set of advisory slot locks; inside the process a counter refuses
// first, so a process that alone already runs the owner's share does not open
// a database session only to be turned away. A nil gate caps nothing.
type OwnerGate struct {
	slots    ownerSlots
	perOwner int

	mu sync.Mutex
	// running counts this process's running jobs per owner. An entry exists
	// only while a job runs, so there are at most CLOUD_WORKERS of them; a
	// restart loses nothing, since the jobs died with the process.
	running map[docsbot.UserID]int
}

// NewOwnerGate lets at most perOwner cloud jobs of one owner run at once.
func NewOwnerGate(slots ownerSlots, perOwner int) *OwnerGate {
	return &OwnerGate{slots: slots, perOwner: perOwner, running: make(map[docsbot.UserID]int)}
}

// enter counts a job of user in this process, or refuses when the process
// already runs perOwner of them.
func (g *OwnerGate) enter(user docsbot.UserID) bool {
	if g == nil {
		return true
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.running[user] >= g.perOwner {
		return false
	}
	g.running[user]++
	return true
}

func (g *OwnerGate) leave(user docsbot.UserID) {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.running[user] <= 1 {
		delete(g.running, user)
		return
	}
	g.running[user]--
}

// takeSlot takes one of user's fleet-wide slots on the session bound to ctx.
func (g *OwnerGate) takeSlot(ctx context.Context, user docsbot.UserID) (bool, error) {
	if g == nil {
		return true, nil
	}
	return g.slots.TryOwnerSlot(ctx, user, g.perOwner)
}

// acquireCloudWork takes, in order, the owner's place in this process, the
// document lock and one of the owner's fleet-wide slots. A refusal at any step
// snoozes the job, which costs no attempt. The returned release frees all three
// and is idempotent: a second call must not undo another job's place.
func acquireCloudWork(ctx context.Context, svc cloudLocker, gate *OwnerGate, log *slog.Logger, user docsbot.UserID, id docsbot.DocumentID) (context.Context, func(), error) {
	if !gate.enter(user) {
		log.DebugContext(ctx, "owner cloud slots busy", "user_id", user, "doc_id", id, "scope", "process")
		return ctx, nil, ownerSnooze()
	}
	workCtx, release, err := svc.LockCloudWork(ctx, user, id)
	if err != nil {
		gate.leave(user)
		if errors.Is(err, docsbot.ErrCloudBusy) {
			log.DebugContext(ctx, "cloud operation busy", "user_id", user, "doc_id", id)
			err = river.JobSnooze(5 * time.Second)
		}
		return ctx, nil, err
	}
	won, err := gate.takeSlot(workCtx, user)
	if err != nil || !won {
		release()
		gate.leave(user)
		if err != nil {
			return ctx, nil, fmt.Errorf("take owner cloud slot: %w", err)
		}
		log.DebugContext(ctx, "owner cloud slots busy", "user_id", user, "doc_id", id, "scope", "fleet")
		return ctx, nil, ownerSnooze()
	}
	return workCtx, sync.OnceFunc(func() {
		release()
		gate.leave(user)
	}), nil
}

func ownerSnooze() error {
	return river.JobSnooze(ownerRetry + rand.N(ownerRetry))
}

// logStarted records that a cloud job got its locks and starts work. queue_wait_ms
// runs from the job's creation: on the first attempt it is the time to first
// job, snoozes included, which is what the capacity runbook measures.
func logStarted(ctx context.Context, log *slog.Logger, msg string, job *rivertype.JobRow, attrs ...any) {
	attrs = append([]any{"job_id", job.ID, "attempt", job.Attempt, "priority", job.Priority,
		"queue_wait_ms", time.Since(job.CreatedAt).Milliseconds()}, attrs...)
	log.InfoContext(ctx, msg, attrs...)
}
