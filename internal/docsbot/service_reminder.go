package docsbot

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// ParseExpiry reads an expiry date the user typed, checked against today in the
// service zone (ParseExpiry).
func (s *Service) ParseExpiry(text string) (Date, error) {
	return ParseExpiry(text, s.now(), s.loc)
}

// ExampleExpiry is a date ParseExpiry accepts, to show the format with: the last
// day of the next year in the service zone.
func (s *Service) ExampleExpiry() Date {
	return Date{Year: s.today().Year + 1, Month: time.December, Day: 31}
}

// ReminderOptions lists the leads the user can choose for an expiry date,
// the furthest first, each with the instant it fires at. A lead whose instant
// is not after now is left out: its window is already open. The day itself
// always stays, since the date is at least tomorrow. The date is checked again
// (checkExpiry): a button from yesterday may carry a date that is today now.
func (s *Service) ReminderOptions(date Date) ([]ReminderOption, error) {
	now := s.now()
	if err := checkExpiry(date, now, s.loc); err != nil {
		return nil, err
	}
	var out []ReminderOption
	for _, lead := range ReminderLeads() {
		if at := remindAt(date, lead, s.loc); at.After(now) {
			out = append(out, ReminderOption{LeadDays: lead, At: at})
		}
	}
	return out, nil
}

// SetReminder sets the document's reminder: lead days before the expiry, at
// remindHour in the service zone. It replaces any earlier one; the job of the
// old version then does nothing. The date and the lead are checked again, as
// time has passed since they were offered: ErrExpiryPast, ErrExpiryTooFar,
// ErrLeadUnavailable. It returns the card with the reminder.
func (s *Service) SetReminder(ctx context.Context, user UserID, id DocumentID, date Date, lead int) (Card, error) {
	now := s.now()
	if err := checkExpiry(date, now, s.loc); err != nil {
		return Card{}, err
	}
	at := remindAt(date, lead, s.loc)
	if !knownLead(lead) || !at.After(now) {
		return Card{}, ErrLeadUnavailable
	}
	if _, err := s.remind.SetReminder(ctx, user, ReminderPlan{Doc: id, ExpiresOn: date, LeadDays: lead, RemindAt: at}); err != nil {
		return Card{}, fmt.Errorf("set reminder: %w", err)
	}
	return s.Card(ctx, user, id)
}

// DeleteReminder removes the document's reminder, if any, and returns the card.
func (s *Service) DeleteReminder(ctx context.Context, user UserID, id DocumentID) (Card, error) {
	if err := s.remind.DeleteReminder(ctx, user, id); err != nil {
		return Card{}, fmt.Errorf("delete reminder: %w", err)
	}
	return s.Card(ctx, user, id)
}

// UpcomingReminders lists up to upcomingLimit of the user's reminders expiring
// today or later in the service zone, soonest first.
func (s *Service) UpcomingReminders(ctx context.Context, user UserID) ([]UpcomingReminder, error) {
	list, err := s.remind.UpcomingReminders(ctx, user, s.today(), upcomingLimit)
	if err != nil {
		return nil, fmt.Errorf("upcoming reminders: %w", err)
	}
	for i := range list {
		list[i].Reminder = s.readReminder(list[i].Reminder)
	}
	return list, nil
}

// DueReminder decides what the job scheduled for the reminder's version does
// now. A reminder that no longer stands is ReminderStale. One whose expiry day
// is already over in the service zone (the worker was down past it) is closed
// without a message, ReminderLapsed: a reminder about a passed date only
// confuses. Otherwise ReminderSend, late or not.
func (s *Service) DueReminder(ctx context.Context, user UserID, id DocumentID, version int64) (ReminderDue, error) {
	r, err := s.remind.DueReminder(ctx, user, id, version)
	if errors.Is(err, ErrNotFound) {
		return ReminderStale, nil
	}
	if err != nil {
		return "", fmt.Errorf("load due reminder: %w", err)
	}
	if s.now().Before(r.ExpiresOn.AddDays(1).In(s.loc)) {
		return ReminderSend, nil
	}
	if err := s.MarkReminderSent(ctx, user, id, version); err != nil {
		return "", err
	}
	return ReminderLapsed, nil
}

// MarkReminderSent closes the reminder of that version; one changed meanwhile
// stays open for its own job.
func (s *Service) MarkReminderSent(ctx context.Context, user UserID, id DocumentID, version int64) error {
	if _, err := s.remind.MarkReminderSent(ctx, user, id, version, s.now()); err != nil {
		return fmt.Errorf("mark reminder sent: %w", err)
	}
	return nil
}

// cardReminder is the document's reminder for its card; nil when it has none.
func (s *Service) cardReminder(ctx context.Context, user UserID, id DocumentID) (*Reminder, error) {
	r, ok, err := s.remind.Reminder(ctx, user, id)
	if err != nil {
		return nil, fmt.Errorf("load reminder: %w", err)
	}
	if !ok {
		return nil, nil
	}
	r = s.readReminder(r)
	return &r, nil
}

// readReminder is a stored reminder as of now: RemindAt in the service zone,
// Expired and Ahead set.
func (s *Service) readReminder(r Reminder) Reminder {
	r.RemindAt = r.RemindAt.In(s.loc)
	r.Expired = s.today().After(r.ExpiresOn)
	r.Ahead = r.SentAt.IsZero() && r.RemindAt.After(s.now())
	return r
}

// countUpcoming counts the reminders UpcomingReminders goes through.
func (s *Service) countUpcoming(ctx context.Context, user UserID) (int, error) {
	n, err := s.remind.CountUpcomingReminders(ctx, user, s.today())
	if err != nil {
		return 0, fmt.Errorf("count upcoming reminders: %w", err)
	}
	return n, nil
}

// today is the current calendar day in the service zone.
func (s *Service) today() Date { return DateOf(s.now().In(s.loc)) }
