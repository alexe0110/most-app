package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// ReminderInserter schedules a reminder's job inside the caller's transaction.
// Declared here, implemented by docsbot/jobs, like JobInserter.
type ReminderInserter interface {
	// InsertReminder schedules the job of r's version at r.RemindAt; a job of
	// the same version already queued makes it a no-op.
	InsertReminder(ctx context.Context, tx pgx.Tx, user docsbot.UserID, r docsbot.Reminder) error
}

// Reminders persists the documents' expiry reminders. It implements the docsbot
// port Reminders; SetReminder schedules the job in the same transaction.
type Reminders struct {
	pool *pgxpool.Pool
	q    *Queries
	jobs ReminderInserter
}

var _ docsbot.Reminders = (*Reminders)(nil)

// NewReminders wires Reminders around an existing pool; jobs schedules the
// reminder jobs that commit together with the row.
func NewReminders(pool *pgxpool.Pool, jobs ReminderInserter) *Reminders {
	return &Reminders{pool: pool, q: New(pool), jobs: jobs}
}

// SetReminder upserts the reminder with a new version and schedules its job,
// in one transaction: a failed insert of the job leaves the old reminder.
func (r *Reminders) SetReminder(ctx context.Context, user docsbot.UserID, p docsbot.ReminderPlan) (docsbot.Reminder, error) {
	docID, uid, err := ids(p.Doc, user)
	if err != nil {
		return docsbot.Reminder{}, err
	}
	var out docsbot.Reminder
	err = inTx(ctx, r.pool, func(q *Queries, tx pgx.Tx) error {
		// Serialize with DeleteUserData before either writes to the queue.
		if err := lockOwner(ctx, q, uid); err != nil {
			return err
		}
		row, err := q.UpsertReminder(ctx, UpsertReminderParams{
			ExpiresOn: pgDate(p.ExpiresOn), LeadDays: int32(p.LeadDays), // lead is one of docsbot.ReminderLeads
			RemindAt: pgtype.Timestamptz{Time: p.RemindAt, Valid: true}, DocumentID: docID, UserID: uid,
		})
		if err != nil {
			return notFoundOr(err, "upsert reminder")
		}
		out = toReminder(row)
		if err := r.jobs.InsertReminder(ctx, tx, user, out); err != nil {
			return fmt.Errorf("schedule reminder: %w", err)
		}
		return nil
	})
	return out, err
}

// Reminder returns the document's reminder; false when it has none.
func (r *Reminders) Reminder(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID) (docsbot.Reminder, bool, error) {
	docID, uid, err := ids(id, user)
	if err != nil {
		return docsbot.Reminder{}, false, err
	}
	row, err := r.q.GetReminder(ctx, GetReminderParams{DocumentID: docID, UserID: uid})
	if errors.Is(err, pgx.ErrNoRows) {
		return docsbot.Reminder{}, false, nil
	}
	if err != nil {
		return docsbot.Reminder{}, false, fmt.Errorf("get reminder: %w", err)
	}
	return toReminder(row), true, nil
}

// DeleteReminder removes the document's reminder, if any.
func (r *Reminders) DeleteReminder(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID) error {
	docID, uid, err := ids(id, user)
	if err != nil {
		return err
	}
	if err := r.q.DeleteReminder(ctx, DeleteReminderParams{DocumentID: docID, UserID: uid}); err != nil {
		return fmt.Errorf("delete reminder: %w", err)
	}
	return nil
}

// UpcomingReminders lists the user's reminders expiring on or after from.
func (r *Reminders) UpcomingReminders(ctx context.Context, user docsbot.UserID, from docsbot.Date, limit int) ([]docsbot.UpcomingReminder, error) {
	uid, err := parseUUID(string(user))
	if err != nil {
		return nil, err
	}
	rows, err := r.q.ListUpcomingReminders(ctx, ListUpcomingRemindersParams{UserID: uid, FromDate: pgDate(from), MaxRows: int32(limit)})
	if err != nil {
		return nil, fmt.Errorf("list upcoming reminders: %w", err)
	}
	out := make([]docsbot.UpcomingReminder, 0, len(rows))
	for _, row := range rows {
		out = append(out, docsbot.UpcomingReminder{Title: row.Title, Reminder: toReminder(DocumentReminder{
			DocumentID: row.DocumentID, ExpiresOn: row.ExpiresOn, LeadDays: row.LeadDays,
			RemindAt: row.RemindAt, Version: row.Version, SentAt: row.SentAt,
		})})
	}
	return out, nil
}

// CountUpcomingReminders counts the user's reminders expiring on or after from.
func (r *Reminders) CountUpcomingReminders(ctx context.Context, user docsbot.UserID, from docsbot.Date) (int, error) {
	uid, err := parseUUID(string(user))
	if err != nil {
		return 0, err
	}
	n, err := r.q.CountUpcomingReminders(ctx, CountUpcomingRemindersParams{UserID: uid, FromDate: pgDate(from)})
	if err != nil {
		return 0, fmt.Errorf("count upcoming reminders: %w", err)
	}
	return int(n), nil
}

// DueReminder returns the open reminder of that version of a live document and
// owner, or ErrNotFound.
func (r *Reminders) DueReminder(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, version int64) (docsbot.Reminder, error) {
	docID, uid, err := ids(id, user)
	if err != nil {
		return docsbot.Reminder{}, err
	}
	row, err := r.q.GetDueReminder(ctx, GetDueReminderParams{DocumentID: docID, UserID: uid, Version: version})
	if err != nil {
		return docsbot.Reminder{}, notFoundOr(err, "get due reminder")
	}
	return toReminder(row), nil
}

// MarkReminderSent closes the open reminder of that version.
func (r *Reminders) MarkReminderSent(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, version int64, at time.Time) (bool, error) {
	docID, uid, err := ids(id, user)
	if err != nil {
		return false, err
	}
	n, err := r.q.MarkReminderSent(ctx, MarkReminderSentParams{
		SentAt: pgtype.Timestamptz{Time: at, Valid: true}, DocumentID: docID, UserID: uid, Version: version,
	})
	if err != nil {
		return false, fmt.Errorf("mark reminder sent: %w", err)
	}
	return n > 0, nil
}

// pgDate is a calendar date as Postgres date; pgx reads and writes its year,
// month and day only, whatever the location.
func pgDate(d docsbot.Date) pgtype.Date {
	return pgtype.Date{Time: d.In(time.UTC), Valid: true}
}

func toReminder(row DocumentReminder) docsbot.Reminder {
	r := docsbot.Reminder{
		DocID:     docsbot.DocumentID(row.DocumentID.String()),
		ExpiresOn: docsbot.DateOf(row.ExpiresOn.Time),
		LeadDays:  int(row.LeadDays),
		RemindAt:  row.RemindAt.Time,
		Version:   row.Version,
	}
	if row.SentAt.Valid {
		r.SentAt = row.SentAt.Time
	}
	return r
}
