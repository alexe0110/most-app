package docsbot

import (
	"strconv"
	"strings"
	"time"
)

const (
	// MaxExpiryYears is how far ahead an expiry date may lie.
	MaxExpiryYears = 30
	// remindHour is the local hour (in the service zone) a reminder fires at.
	remindHour = 10
	// upcomingLimit caps the upcoming-expiry list.
	upcomingLimit = 10
)

// ReminderLeads are the days before the expiry a reminder can fire on, the
// furthest first: a month, a week and a day ahead, and on the day itself. The
// document_reminders check constraint lists the same values.
func ReminderLeads() []int { return []int{30, 7, 1, 0} }

// Date is a calendar day with no time and no zone: an expiry is a date, and
// the instant it maps to depends on the zone it is read in.
type Date struct {
	Year  int
	Month time.Month
	Day   int
}

// NewDate returns the date, false when it is not on the calendar (31.02,
// 29.02 of a common year).
func NewDate(year int, month time.Month, day int) (Date, bool) {
	d := Date{Year: year, Month: month, Day: day}
	return d, DateOf(d.In(time.UTC)) == d
}

// DateOf is the calendar day of t in t's own location.
func DateOf(t time.Time) Date {
	y, m, d := t.Date()
	return Date{Year: y, Month: m, Day: d}
}

// In is the start of the day in loc.
func (d Date) In(loc *time.Location) time.Time {
	return time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, loc)
}

// AddDays is the date n days later (earlier for a negative n).
func (d Date) AddDays(n int) Date {
	return DateOf(time.Date(d.Year, d.Month, d.Day+n, 0, 0, 0, 0, time.UTC))
}

// After reports whether d is a later day than o.
func (d Date) After(o Date) bool { return d.In(time.UTC).After(o.In(time.UTC)) }

// IsZero reports whether d is the zero Date.
func (d Date) IsZero() bool { return d == Date{} }

// Reminder is a document's expiry reminder. Version identifies this exact
// setting: every change takes a new one, and a job scheduled for an older one
// does nothing. SentAt is zero until the reminder is closed. The Service returns
// RemindAt in its zone and sets Expired and Ahead, so that a channel needs no
// clock of its own; the repository leaves both false.
type Reminder struct {
	DocID     DocumentID
	ExpiresOn Date
	LeadDays  int
	RemindAt  time.Time
	Version   int64
	SentAt    time.Time
	// Expired: the expiry day is over. A document that expires today still holds.
	Expired bool
	// Ahead: the reminder is still to come. False once it is closed, sent or
	// not, and once its time has passed with the job still due.
	Ahead bool
}

// ReminderPlan is the reminder to store for a document.
type ReminderPlan struct {
	Doc       DocumentID
	ExpiresOn Date
	LeadDays  int
	RemindAt  time.Time
}

// UpcomingReminder is a reminder in the upcoming-expiry list, with its
// document's title.
type UpcomingReminder struct {
	Reminder
	Title string
}

// ReminderOption is a lead the user can choose for an expiry date, with the
// instant it fires at in the service zone.
type ReminderOption struct {
	LeadDays int
	At       time.Time
}

// ReminderDue is what a scheduled reminder job does when it runs.
type ReminderDue string

// Reminder job outcomes.
const (
	// ReminderSend: the reminder is current and its expiry has not ended; notify the user.
	ReminderSend ReminderDue = "send"
	// ReminderStale: nothing to do — the reminder was changed, deleted or sent,
	// or its document or owner is gone.
	ReminderStale ReminderDue = "stale"
	// ReminderLapsed: the expiry day ended before the job ran (downtime); the
	// reminder was closed without a message.
	ReminderLapsed ReminderDue = "lapsed"
)

// ParseExpiry reads an expiry date typed as Д.М.ГГГГ (one or two digits for the
// day and month, four for the year, dots only, spaces around ignored) and
// checks it against today in loc: see checkExpiry.
func ParseExpiry(text string, now time.Time, loc *time.Location) (Date, error) {
	parts := strings.Split(strings.TrimSpace(text), ".")
	if len(parts) != 3 || !digits(parts[0], 1, 2) || !digits(parts[1], 1, 2) || !digits(parts[2], 4, 4) {
		return Date{}, ErrExpiryFormat
	}
	day, _ := strconv.Atoi(parts[0]) // digits checked above
	month, _ := strconv.Atoi(parts[1])
	year, _ := strconv.Atoi(parts[2])
	date, ok := NewDate(year, time.Month(month), day)
	if !ok {
		return Date{}, ErrExpiryNoSuchDate
	}
	return date, checkExpiry(date, now, loc)
}

// digits reports whether s is between lo and hi ASCII digits.
func digits(s string, lo, hi int) bool {
	if len(s) < lo || len(s) > hi {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// checkExpiry refuses an expiry that is today or past (ErrExpiryPast) or more
// than MaxExpiryYears ahead (ErrExpiryTooFar), today being the day of now in loc.
func checkExpiry(date Date, now time.Time, loc *time.Location) error {
	today := DateOf(now.In(loc))
	switch {
	case !date.After(today):
		return ErrExpiryPast
	case date.After(DateOf(today.In(time.UTC).AddDate(MaxExpiryYears, 0, 0))):
		return ErrExpiryTooFar
	}
	return nil
}

// remindAt is when a reminder lead days before the expiry fires: remindHour
// local time in loc on that day.
func remindAt(expires Date, lead int, loc *time.Location) time.Time {
	return time.Date(expires.Year, expires.Month, expires.Day-lead, remindHour, 0, 0, 0, loc)
}

// knownLead reports whether lead is one of ReminderLeads.
func knownLead(lead int) bool {
	for _, l := range ReminderLeads() {
		if l == lead {
			return true
		}
	}
	return false
}
