package telegram

import (
	"context"
	"log/slog"
	"time"
)

// Schedule is how often Watch reconciles and how it backs off after a failed
// pass.
type Schedule struct {
	Every    time.Duration // between successful passes
	RetryMin time.Duration // the first wait after a failure
	RetryMax time.Duration // the cap of the doubling waits after failures
}

// ReconcileSchedule is the production schedule: a missed charge is found
// within minutes, and a broken ledger or database is retried without
// flooding the log.
func ReconcileSchedule() Schedule {
	return Schedule{Every: 5 * time.Minute, RetryMin: time.Minute, RetryMax: 30 * time.Minute}
}

// Watch reconciles the Stars ledger on schedule s until ctx is done, starting
// from offset from. The cursor lives in memory only: a restart passes the
// whole ledger again, which changes nothing that is already recorded.
func (p Payments) Watch(ctx context.Context, d Reconciliation, from int, s Schedule) {
	cursor, retry := from, time.Duration(0)
	timer := time.NewTimer(s.Every)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		pass, err := p.Reconcile(ctx, d, cursor)
		cursor = pass.Next
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			retry = s.backoff(retry)
			p.log.ErrorContext(ctx, "stars reconcile failed", "err", err, "retry_in", retry)
			timer.Reset(retry)
		default:
			retry = 0
			pass.Log(ctx, p.log)
			timer.Reset(s.Every)
		}
	}
}

// backoff is the wait after a failed pass, given the wait after the previous
// one (zero after a success): it doubles from RetryMin up to RetryMax.
func (s Schedule) backoff(prev time.Duration) time.Duration {
	return min(max(2*prev, s.RetryMin), s.RetryMax)
}

// Log reports a successful pass. Open support cases make it a warning: each
// one is a charge taken that gave nothing yet.
func (p Pass) Log(ctx context.Context, log *slog.Logger) {
	level := slog.LevelInfo
	if p.OpenCases > 0 {
		level = slog.LevelWarn
	}
	log.Log(ctx, level, "stars reconciled", "restored", p.Restored, "refunded", p.Refunded,
		"cases", p.Cases, "failed", p.Failed, "open_cases", p.OpenCases)
}
