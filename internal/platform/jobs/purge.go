package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
)

// purgeInterval is how often soft-deleted users are hard-deleted.
const purgeInterval = 24 * time.Hour

// retention is how long product events and feedback links are kept. Retention and
// activation metrics look at most a month back, so half a year is generous;
// anything older is not needed and is not kept. The value is the one the privacy
// policy promises.
const retention = 180 * 24 * time.Hour

// PurgeUsersArgs is the periodic job that hard-deletes soft-deleted users. It
// carries no payload.
type PurgeUsersArgs struct{}

// Kind implements river.JobArgs.
func (PurgeUsersArgs) Kind() string { return "purge_users" }

// foreignKeyViolation is the SQLSTATE of a delete that an ON DELETE RESTRICT
// foreign key refuses.
const foreignKeyViolation = "23503"

// purgeUsersWorker removes soft-deleted users, and product events and feedback
// links past their retention. A user's bot data goes with them via the ON DELETE
// CASCADE foreign keys. Deleting data is per bot: a bot whose data must outlive a
// deletion in another bot references users with ON DELETE RESTRICT, and such a
// user stays (soft-deleted) until that bot is done with them.
type purgeUsersWorker struct {
	river.WorkerDefaults[PurgeUsersArgs]
	pool *pgxpool.Pool
	log  *slog.Logger
}

// Work runs the purge. Plain SQL, not a sqlc query: users and events are platform
// tables (events and feedback_messages are shared by all bots) and platform must
// not import a bot's adapter (depguard). The deletes are independent, so they need
// no shared transaction: a failure of a later one fails the job and the earlier
// ones are simply no-ops on the retry.
func (w *purgeUsersWorker) Work(ctx context.Context, _ *river.Job[PurgeUsersArgs]) error {
	purged, kept, err := w.purgeUsers(ctx)
	if err != nil {
		return err
	}
	w.log.InfoContext(ctx, "purged soft-deleted users", "count", purged, "kept_by_other_bots", kept)

	tag, err := w.pool.Exec(ctx, `delete from events where created_at < $1`, time.Now().Add(-retention))
	if err != nil {
		return fmt.Errorf("purge old events: %w", err)
	}
	w.log.InfoContext(ctx, "purged old events", "count", tag.RowsAffected())

	tag, err = w.pool.Exec(ctx, `delete from feedback_messages where created_at < $1`, time.Now().Add(-retention))
	if err != nil {
		return fmt.Errorf("purge old feedback links: %w", err)
	}
	w.log.InfoContext(ctx, "purged old feedback links", "count", tag.RowsAffected())
	return nil
}

// purgeUsers deletes soft-deleted users one by one, so a user another bot still
// holds (a RESTRICT foreign key) is skipped instead of failing the rest.
func (w *purgeUsersWorker) purgeUsers(ctx context.Context) (purged, kept int, err error) {
	rows, err := w.pool.Query(ctx, `select id from users where deleted_at is not null`)
	if err != nil {
		return 0, 0, fmt.Errorf("list soft-deleted users: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, 0, fmt.Errorf("list soft-deleted users: %w", err)
	}
	for _, id := range ids {
		// deleted_at is checked again: the user may have come back meanwhile.
		tag, err := w.pool.Exec(ctx, `delete from users where id = $1 and deleted_at is not null`, id)
		var pgErr *pgconn.PgError
		switch {
		case errors.As(err, &pgErr) && pgErr.Code == foreignKeyViolation:
			kept++
		case err != nil:
			return purged, kept, fmt.Errorf("purge soft-deleted user: %w", err)
		default:
			purged += int(tag.RowsAffected())
		}
	}
	return purged, kept, nil
}

// RegisterPurgeUsers adds the purge_users worker and returns a daily periodic
// job. Call it before passing workers to New.
func RegisterPurgeUsers(workers *river.Workers, pool *pgxpool.Pool, log *slog.Logger) *river.PeriodicJob {
	river.AddWorker(workers, &purgeUsersWorker{pool: pool, log: log})
	return river.NewPeriodicJob(
		river.PeriodicInterval(purgeInterval),
		func() (river.JobArgs, *river.InsertOpts) { return PurgeUsersArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: false},
	)
}
