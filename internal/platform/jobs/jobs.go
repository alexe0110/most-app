package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"
)

// Queue defaults; retries use River's default backoff.
const (
	maxWorkers  = 5
	maxAttempts = 5
	jobTimeout  = 5 * time.Minute
	// rescueStuckJobsAfter must exceed jobTimeout: a job left running by a
	// crashed worker is picked up after ~10 minutes instead of River's 1h default.
	rescueStuckJobsAfter = 10 * time.Minute
)

// Inserter enqueues and cancels jobs without working them. It is built before
// the workers exist, so the code the workers depend on can hold it without a
// dependency cycle (workers -> service -> repository -> inserter).
type Inserter struct {
	river *river.Client[pgx.Tx]
}

// Client is an Inserter that also works the jobs: start/stop the workers. River
// is not exposed beyond its job-args and option types.
type Client struct {
	*Inserter
}

// NewInserter builds an insert-only client bound to pool: no queues and no
// workers, so River skips its check that a job kind has a registered worker.
// Jobs it inserts are worked by the client from New, in this or another process.
// The River schema must be ready first.
func NewInserter(pool *pgxpool.Pool, log *slog.Logger) (*Inserter, error) {
	rc, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		// Defaults are stored on the job row at insert time, so they must match New.
		MaxAttempts: maxAttempts,
		Logger:      log,
	})
	if err != nil {
		return nil, fmt.Errorf("new river inserter: %w", err)
	}
	return &Inserter{river: rc}, nil
}

// New builds a River client bound to pool that works jobs. workers must have at
// least one worker registered; queues adds (or overrides) named queues next to
// the default one; periodic lists scheduled jobs. The River schema must be ready first.
func New(pool *pgxpool.Pool, log *slog.Logger, workers *river.Workers, queues map[string]river.QueueConfig, periodic ...*river.PeriodicJob) (*Client, error) {
	qs := map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: maxWorkers}}
	for name, qc := range queues {
		qs[name] = qc
	}
	rc, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		Queues:               qs,
		Workers:              workers,
		PeriodicJobs:         periodic,
		MaxAttempts:          maxAttempts,
		JobTimeout:           jobTimeout,
		RescueStuckJobsAfter: rescueStuckJobsAfter,
		Logger:               log,
	})
	if err != nil {
		return nil, fmt.Errorf("new river client: %w", err)
	}
	return &Client{Inserter: &Inserter{river: rc}}, nil
}

// Start begins working jobs. Cancel ctx later for a graceful shutdown.
func (c *Client) Start(ctx context.Context) error {
	if err := c.river.Start(ctx); err != nil {
		return fmt.Errorf("start river: %w", err)
	}
	return nil
}

// Stop drains in-flight jobs, giving up when ctx is done.
func (c *Client) Stop(ctx context.Context) error {
	if err := c.river.Stop(ctx); err != nil {
		return fmt.Errorf("stop river: %w", err)
	}
	return nil
}

// Stopped is the River lifecycle signal. Read it after Start; a closed channel
// means the client stopped. It does not measure whether jobs are progressing.
func (c *Client) Stopped() <-chan struct{} {
	return c.river.Stopped()
}

// Insert enqueues a job on its own connection.
func (i *Inserter) Insert(ctx context.Context, args river.JobArgs, opts *river.InsertOpts) (*rivertype.JobInsertResult, error) {
	res, err := i.river.Insert(ctx, args, opts)
	if err != nil {
		return nil, fmt.Errorf("insert job: %w", err)
	}
	return res, nil
}

// InsertTx enqueues a job inside tx, so the job and the data change commit or
// roll back together.
func (i *Inserter) InsertTx(ctx context.Context, tx pgx.Tx, args river.JobArgs, opts *river.InsertOpts) (*rivertype.JobInsertResult, error) {
	res, err := i.river.InsertTx(ctx, tx, args, opts)
	if err != nil {
		return nil, fmt.Errorf("insert job in tx: %w", err)
	}
	return res, nil
}

// OldestWaitingJobAge measures the time since the oldest unfinished queued
// job was created. Waiting includes scheduled and retryable jobs.
func (i *Inserter) OldestWaitingJobAge(ctx context.Context, queue string) (time.Duration, error) {
	// River exposes ordering by scheduled_at and ID, but neither represents
	// creation order after snoozes or concurrent inserts in long transactions.
	params := river.NewJobListParams().
		Queues(queue).
		States(rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateScheduled, rivertype.JobStateRetryable).
		Where(`not exists (
			select 1 from river_job older
			where older.queue = river_job.queue
			  and older.state in ('available', 'pending', 'scheduled', 'retryable')
			  and older.created_at < river_job.created_at)`).
		First(1)
	res, err := i.river.JobList(ctx, params)
	if err != nil {
		return 0, fmt.Errorf("list oldest waiting job: %w", err)
	}
	if len(res.Jobs) == 0 {
		return 0, nil
	}
	return max(0, time.Since(res.Jobs[0].CreatedAt)), nil
}

// LiveJobsAtLeastTx reports, as seen from tx, whether queue holds at least n
// waiting or running jobs whose args contain match (JSON containment, which
// River's GIN index on args serves).
func (i *Inserter) LiveJobsAtLeastTx(ctx context.Context, tx pgx.Tx, queue string, match map[string]string, n int) (bool, error) {
	contained, err := json.Marshal(match)
	if err != nil {
		return false, fmt.Errorf("encode job args match: %w", err)
	}
	params := river.NewJobListParams().
		Queues(queue).
		States(rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning,
			rivertype.JobStateScheduled, rivertype.JobStateRetryable).
		Where("args @> @args_match::jsonb", river.NamedArgs{"args_match": string(contained)}).
		First(n)
	res, err := i.river.JobListTx(ctx, tx, params)
	if err != nil {
		return false, fmt.Errorf("list live jobs: %w", err)
	}
	return len(res.Jobs) >= n, nil
}

// DeleteJobsByArg removes queued (not yet running) jobs of the given kind whose
// JSON argument argKey equals argVal, returning how many were deleted. Running
// jobs are left to finish. argKey must be a trusted constant (a job-args field
// name), never user input, since it is interpolated into the query.
func (i *Inserter) DeleteJobsByArg(ctx context.Context, kind, argKey, argVal string) (int, error) {
	return i.deleteJobsByArg(ctx, nil, kind, argKey, argVal)
}

// DeleteJobsByArgTx removes queued jobs in the caller's transaction.
func (i *Inserter) DeleteJobsByArgTx(ctx context.Context, tx pgx.Tx, kind, argKey, argVal string) (int, error) {
	return i.deleteJobsByArg(ctx, tx, kind, argKey, argVal)
}

func (i *Inserter) deleteJobsByArg(ctx context.Context, tx pgx.Tx, kind, argKey, argVal string) (int, error) {
	params := river.NewJobDeleteManyParams().
		Kinds(kind).
		States(
			rivertype.JobStateAvailable,
			rivertype.JobStateScheduled,
			rivertype.JobStateRetryable,
			rivertype.JobStatePending,
		).
		Where(fmt.Sprintf("args ->> '%s' = @val", argKey), river.NamedArgs{"val": argVal}).
		First(100)
	total := 0
	for {
		var res *river.JobDeleteManyResult
		var err error
		if tx != nil {
			res, err = i.river.JobDeleteManyTx(ctx, tx, params)
		} else {
			res, err = i.river.JobDeleteMany(ctx, params)
		}
		if err != nil {
			return total, fmt.Errorf("delete jobs by arg: %w", err)
		}
		total += len(res.Jobs)
		if len(res.Jobs) < 100 {
			return total, nil
		}
	}
}
