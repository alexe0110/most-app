package docsbottest

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// FakeReminders is the Reminders port in memory. A reminder lives as long as
// its document in Repo: one whose document is gone (deleted, or with the
// user's data) reads as absent, as the database cascade makes it. Every
// SetReminder records the job it would schedule in Jobs.
type FakeReminders struct {
	mu   sync.Mutex
	Repo docsbot.Repo
	Rows map[docsbot.DocumentID]FakeReminder
	// Jobs are the scheduled reminder jobs, in insertion order.
	Jobs []ReminderJob
	// Calls counts the port calls by method name, for call budgets.
	Calls map[string]int
	// Err fails every method when set.
	Err error
	seq int64
}

// FakeReminder is a stored reminder with its owner.
type FakeReminder struct {
	User docsbot.UserID
	docsbot.Reminder
}

// ReminderJob is a scheduled reminder job: the version it fires for, and when.
type ReminderJob struct {
	User    docsbot.UserID
	Doc     docsbot.DocumentID
	Version int64
	At      time.Time
}

var _ docsbot.Reminders = (*FakeReminders)(nil)

// NewFakeReminders keeps reminders of repo's documents.
func NewFakeReminders(repo docsbot.Repo) *FakeReminders {
	return &FakeReminders{Repo: repo, Rows: map[docsbot.DocumentID]FakeReminder{}, Calls: map[string]int{}}
}

// call counts a call of method and returns Err.
func (f *FakeReminders) call(method string) error {
	f.Calls[method]++
	return f.Err
}

// live returns the user's reminder of a document that still exists.
func (f *FakeReminders) live(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID) (FakeReminder, bool) {
	row, ok := f.Rows[id]
	if !ok || row.User != user {
		return FakeReminder{}, false
	}
	if _, err := f.Repo.DocumentByID(ctx, user, id); err != nil {
		return FakeReminder{}, false
	}
	return row, true
}

// SetReminder stores the plan as a new version and records its job.
func (f *FakeReminders) SetReminder(ctx context.Context, user docsbot.UserID, p docsbot.ReminderPlan) (docsbot.Reminder, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("SetReminder"); err != nil {
		return docsbot.Reminder{}, err
	}
	if _, err := f.Repo.DocumentByID(ctx, user, p.Doc); err != nil {
		return docsbot.Reminder{}, err
	}
	f.seq++
	r := docsbot.Reminder{DocID: p.Doc, ExpiresOn: p.ExpiresOn, LeadDays: p.LeadDays, RemindAt: p.RemindAt, Version: f.seq}
	f.Rows[p.Doc] = FakeReminder{User: user, Reminder: r}
	f.Jobs = append(f.Jobs, ReminderJob{User: user, Doc: p.Doc, Version: r.Version, At: r.RemindAt})
	return r, nil
}

// Reminder returns the document's reminder.
func (f *FakeReminders) Reminder(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID) (docsbot.Reminder, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("Reminder"); err != nil {
		return docsbot.Reminder{}, false, err
	}
	row, ok := f.live(ctx, user, id)
	return row.Reminder, ok, nil
}

// DeleteReminder drops the user's reminder of the document.
func (f *FakeReminders) DeleteReminder(_ context.Context, user docsbot.UserID, id docsbot.DocumentID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("DeleteReminder"); err != nil {
		return err
	}
	if row, ok := f.Rows[id]; ok && row.User == user {
		delete(f.Rows, id)
	}
	return nil
}

// UpcomingReminders lists the user's live reminders expiring on or after from.
func (f *FakeReminders) UpcomingReminders(ctx context.Context, user docsbot.UserID, from docsbot.Date, limit int) ([]docsbot.UpcomingReminder, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("UpcomingReminders"); err != nil {
		return nil, err
	}
	var out []docsbot.UpcomingReminder
	for id := range f.Rows {
		row, ok := f.live(ctx, user, id)
		if !ok || from.After(row.ExpiresOn) {
			continue
		}
		doc, _ := f.Repo.DocumentByID(ctx, user, id) // live checked it exists
		out = append(out, docsbot.UpcomingReminder{Reminder: row.Reminder, Title: doc.Title})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ExpiresOn != out[j].ExpiresOn {
			return out[j].ExpiresOn.After(out[i].ExpiresOn)
		}
		return out[i].DocID < out[j].DocID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// CountUpcomingReminders counts what UpcomingReminders lists without a limit.
func (f *FakeReminders) CountUpcomingReminders(ctx context.Context, user docsbot.UserID, from docsbot.Date) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("CountUpcomingReminders"); err != nil {
		return 0, err
	}
	n := 0
	for id := range f.Rows {
		if row, ok := f.live(ctx, user, id); ok && !from.After(row.ExpiresOn) {
			n++
		}
	}
	return n, nil
}

// DueReminder returns the open reminder of that version, or ErrNotFound.
func (f *FakeReminders) DueReminder(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, version int64) (docsbot.Reminder, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("DueReminder"); err != nil {
		return docsbot.Reminder{}, err
	}
	row, ok := f.live(ctx, user, id)
	if !ok || row.Version != version || !row.SentAt.IsZero() {
		return docsbot.Reminder{}, docsbot.ErrNotFound
	}
	return row.Reminder, nil
}

// MarkReminderSent closes the open reminder of that version.
func (f *FakeReminders) MarkReminderSent(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, version int64, at time.Time) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("MarkReminderSent"); err != nil {
		return false, err
	}
	row, ok := f.live(ctx, user, id)
	if !ok || row.Version != version || !row.SentAt.IsZero() {
		return false, nil
	}
	row.SentAt = at
	f.Rows[id] = row
	return true, nil
}

// Get returns the stored reminder of a document, whoever owns it.
func (f *FakeReminders) Get(id docsbot.DocumentID) (FakeReminder, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	row, ok := f.Rows[id]
	return row, ok
}

// Scheduled returns a copy of the recorded jobs.
func (f *FakeReminders) Scheduled() []ReminderJob {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]ReminderJob(nil), f.Jobs...)
}
