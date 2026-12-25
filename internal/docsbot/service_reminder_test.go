package docsbot_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
)

// reminderEnv is a Service in the service zone UTC+5 over fakes, with a clock
// the test moves and one saved document of user.
type reminderEnv struct {
	svc  *docsbot.Service
	repo *docsbottest.FakeRepo
	rem  *docsbottest.FakeReminders
	now  time.Time
	doc  docsbot.Document
}

func newReminderEnv(t *testing.T, now time.Time) *reminderEnv {
	t.Helper()
	repo := docsbottest.NewFakeRepo()
	e := &reminderEnv{repo: repo, rem: docsbottest.NewFakeReminders(repo), now: now}
	e.svc = docsbottest.NewCloudsService(repo, docsbottest.Google(docsbottest.FakeStorage{}), docsbottest.Ports{
		Files: docsbottest.NoFiles{}, Uploads: &docsbottest.FakeUploads{Repo: repo}, Folders: repo,
		Status: docsbottest.NewFakeStatus(repo), Syncs: &docsbottest.FakeSyncs{Repo: repo}, Reminders: e.rem,
	}, docsbot.WithClock(func() time.Time { return e.now }), docsbot.WithLocation(almaty()))
	e.doc = e.seed("Паспорт")
	return e
}

func (e *reminderEnv) seed(title string) docsbot.Document {
	return e.repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Kind: docsbot.KindDocument, Category: docsbot.CatPassport, Title: title})
}

// local is a wall-clock time in the service zone.
func local(y int, m time.Month, d, h, minute int) time.Time {
	return time.Date(y, m, d, h, minute, 0, 0, almaty())
}

func (e *reminderEnv) set(t *testing.T, date docsbot.Date, lead int) docsbot.Card {
	t.Helper()
	card, err := e.svc.SetReminder(t.Context(), user, e.doc.ID, date, lead)
	require.NoError(t, err)
	return card
}

// A lead is offered while its moment, 10:00 in the service zone that many days
// before the expiry, is still ahead; the day itself always is.
func TestService_ReminderOptions(t *testing.T) {
	tests := []struct {
		name    string
		now     time.Time
		date    docsbot.Date
		want    []int
		wantErr error
	}{
		{"far expiry: every lead", local(2026, 12, 22, 12, 0), day(2027, 12, 31), []int{30, 7, 1, 0}, nil},
		{"in two weeks: the month has passed", local(2026, 12, 22, 12, 0), day(2027, 1, 5), []int{7, 1, 0}, nil},
		{"the week opened this morning", local(2026, 12, 22, 12, 0), day(2026, 12, 29), []int{1, 0}, nil},
		{"the week opens at 10:00 today", local(2026, 12, 22, 9, 59), day(2026, 12, 29), []int{7, 1, 0}, nil},
		{"the week opens exactly now: not ahead, no longer offered", local(2026, 12, 22, 10, 0), day(2026, 12, 29), []int{1, 0}, nil},
		{"the day itself exactly now: still the only one left", local(2026, 12, 23, 10, 0), day(2026, 12, 24), []int{0}, nil},
		{"evening in UTC is the next day in the zone", time.Date(2026, 12, 22, 20, 0, 0, 0, time.UTC), day(2026, 12, 24), []int{1, 0}, nil},
		{"29 February is offered as such", local(2028, 1, 1, 12, 0), day(2028, 2, 29), []int{30, 7, 1, 0}, nil},
		{"tomorrow, after 10:00: the day only", local(2026, 12, 22, 12, 0), day(2026, 12, 23), []int{0}, nil},
		{"tomorrow, before 10:00: a day ahead too", local(2026, 12, 22, 9, 0), day(2026, 12, 23), []int{1, 0}, nil},
		{"today", local(2026, 12, 22, 9, 0), day(2026, 12, 22), nil, docsbot.ErrExpiryPast},
		{"a button from yesterday", local(2026, 12, 23, 0, 5), day(2026, 12, 23), nil, docsbot.ErrExpiryPast},
		{"too far", local(2026, 12, 22, 9, 0), day(2057, 1, 1), nil, docsbot.ErrExpiryTooFar},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newReminderEnv(t, tt.now)

			opts, err := e.svc.ReminderOptions(tt.date)

			require.ErrorIs(t, err, tt.wantErr)
			var leads []int
			for _, o := range opts {
				leads = append(leads, o.LeadDays)
				want := time.Date(tt.date.Year, tt.date.Month, tt.date.Day-o.LeadDays, 10, 0, 0, 0, almaty())
				require.True(t, want.Equal(o.At), "lead %d fires at %v, not %v", o.LeadDays, want, o.At)
				require.Equal(t, "10:00", o.At.Format("15:04"), "shown in the service zone")
			}
			require.Equal(t, tt.want, leads)
		})
	}
}

// Saving checks the date and the lead again: the window may have closed
// since they were offered. Nothing is stored or scheduled on a refusal.
func TestService_SetReminder(t *testing.T) {
	now := local(2026, 12, 22, 12, 0)
	tests := []struct {
		name    string
		doc     func(e *reminderEnv) docsbot.DocumentID
		date    docsbot.Date
		lead    int
		wantErr error
		wantAt  time.Time
	}{
		{"a month ahead", nil, day(2027, 12, 31), 30, nil, local(2027, 12, 1, 10, 0)},
		{"on the day of a leap day", nil, day(2028, 2, 29), 0, nil, local(2028, 2, 29, 10, 0)},
		{"a week before 1 March of a leap year", nil, day(2028, 3, 1), 7, nil, local(2028, 2, 23, 10, 0)},
		{"the window already opened", nil, day(2026, 12, 29), 7, docsbot.ErrLeadUnavailable, time.Time{}},
		{"a negative lead", nil, day(2027, 12, 31), -1, docsbot.ErrLeadUnavailable, time.Time{}},
		{"a date too far", nil, day(2057, 1, 1), 0, docsbot.ErrExpiryTooFar, time.Time{}},
		{"a lead that is not offered", nil, day(2027, 12, 31), 5, docsbot.ErrLeadUnavailable, time.Time{}},
		{"a date that is today now", nil, day(2026, 12, 22), 0, docsbot.ErrExpiryPast, time.Time{}},
		{"another user's document", func(e *reminderEnv) docsbot.DocumentID {
			return e.repo.Seed(docsbot.Document{UserID: stranger, Status: docsbot.StatusSaved, Title: "Чужой"}).ID
		}, day(2027, 12, 31), 30, docsbot.ErrNotFound, time.Time{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newReminderEnv(t, now)
			id := e.doc.ID
			if tt.doc != nil {
				id = tt.doc(e)
			}

			card, err := e.svc.SetReminder(t.Context(), user, id, tt.date, tt.lead)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				require.Empty(t, e.rem.Scheduled(), "nothing scheduled")
				_, stored := e.rem.Get(id)
				require.False(t, stored, "nothing stored")
				return
			}
			require.NoError(t, err)
			require.NotNil(t, card.Reminder)
			require.Equal(t, tt.date, card.Reminder.ExpiresOn)
			require.True(t, tt.wantAt.Equal(card.Reminder.RemindAt))
			require.Equal(t, almaty().String(), card.Reminder.RemindAt.Location().String(), "the card shows the service zone")
			require.Equal(t, []docsbottest.ReminderJob{{User: user, Doc: id, Version: card.Reminder.Version, At: card.Reminder.RemindAt}}, e.rem.Scheduled())
		})
	}
}

// What a scheduled job finds when it runs: it sends a reminder that still
// stands, once, and does nothing for a stale version, a deleted reminder,
// document or user. Downtime that outlasts the expiry day closes the reminder
// without a message.
func TestService_DueReminder(t *testing.T) {
	expires := day(2027, 1, 31)
	tests := []struct {
		name   string
		change func(t *testing.T, e *reminderEnv, version int64) int64 // returns the version the job carries
		runAt  time.Time
		want   []docsbot.ReminderDue // outcomes of successive runs of the job
	}{
		{"fires once, a repeated run does nothing", nil, local(2027, 1, 24, 10, 0),
			[]docsbot.ReminderDue{docsbot.ReminderSend, docsbot.ReminderStale}},
		{"edited before it fired: the old job is stale", func(t *testing.T, e *reminderEnv, v int64) int64 {
			e.set(t, expires, 1)
			return v
		}, local(2027, 1, 24, 10, 0), []docsbot.ReminderDue{docsbot.ReminderStale}},
		{"edited before it fired: the new job sends", func(t *testing.T, e *reminderEnv, _ int64) int64 {
			return e.set(t, expires, 1).Reminder.Version
		}, local(2027, 1, 30, 10, 0), []docsbot.ReminderDue{docsbot.ReminderSend}},
		{"deleted while queued", func(t *testing.T, e *reminderEnv, v int64) int64 {
			_, err := e.svc.DeleteReminder(t.Context(), user, e.doc.ID)
			require.NoError(t, err)
			return v
		}, local(2027, 1, 24, 10, 0), []docsbot.ReminderDue{docsbot.ReminderStale}},
		{"deleted and set again: the old job is stale", func(t *testing.T, e *reminderEnv, v int64) int64 {
			_, err := e.svc.DeleteReminder(t.Context(), user, e.doc.ID)
			require.NoError(t, err)
			e.set(t, expires, 7)
			return v
		}, local(2027, 1, 24, 10, 0), []docsbot.ReminderDue{docsbot.ReminderStale}},
		{"document deleted", func(t *testing.T, e *reminderEnv, v int64) int64 {
			_, err := e.svc.Delete(t.Context(), user, e.doc.ID)
			require.NoError(t, err)
			return v
		}, local(2027, 1, 24, 10, 0), []docsbot.ReminderDue{docsbot.ReminderStale}},
		{"user's data deleted", func(t *testing.T, e *reminderEnv, v int64) int64 {
			require.NoError(t, e.repo.DeleteUserData(t.Context(), user))
			return v
		}, local(2027, 1, 24, 10, 0), []docsbot.ReminderDue{docsbot.ReminderStale}},
		{"late, on the last minute of the expiry day", nil, local(2027, 1, 31, 23, 59),
			[]docsbot.ReminderDue{docsbot.ReminderSend}},
		{"late, after the expiry day: closed silently", nil, local(2027, 2, 1, 0, 0),
			[]docsbot.ReminderDue{docsbot.ReminderLapsed, docsbot.ReminderStale}},
		{"the expiry day is over in the zone, not yet in UTC", nil, time.Date(2027, 1, 31, 19, 30, 0, 0, time.UTC),
			[]docsbot.ReminderDue{docsbot.ReminderLapsed}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newReminderEnv(t, local(2026, 12, 22, 12, 0))
			version := e.set(t, expires, 7).Reminder.Version
			if tt.change != nil {
				version = tt.change(t, e, version)
			}
			e.now = tt.runAt

			for i, want := range tt.want {
				got, err := e.svc.DueReminder(t.Context(), user, e.doc.ID, version)
				require.NoError(t, err)
				require.Equal(t, want, got, "run %d", i+1)
				if got == docsbot.ReminderSend {
					require.NoError(t, e.svc.MarkReminderSent(t.Context(), user, e.doc.ID, version))
				}
			}
		})
	}
}

// The card is told whether the expiry is over and the reminder still to come,
// both by the service clock in the service zone. The reminder is for 7 days
// before the expiry, at 10:00.
func TestService_Card_reminderState(t *testing.T) {
	expires := day(2027, 1, 31)
	tests := []struct {
		name        string
		now         time.Time
		sent        bool
		wantExpired bool
		wantAhead   bool
	}{
		{"weeks before", local(2027, 1, 1, 12, 0), false, false, true},
		{"a minute before the reminder", local(2027, 1, 24, 9, 59), false, false, true},
		{"the moment of the reminder, not sent yet", local(2027, 1, 24, 10, 0), false, false, false},
		{"sent", local(2027, 1, 24, 10, 1), true, false, false},
		{"closed ahead of its time", local(2027, 1, 1, 12, 0), true, false, false},
		{"expires tomorrow", local(2027, 1, 30, 23, 59), true, false, false},
		{"expires today, first minute", local(2027, 1, 31, 0, 0), true, false, false},
		{"expires today, last minute", local(2027, 1, 31, 23, 59), true, false, false},
		{"expired yesterday", local(2027, 2, 1, 0, 0), true, true, false},
		{"expired in the zone, not yet in UTC", time.Date(2027, 1, 31, 19, 30, 0, 0, time.UTC), true, true, false},
		{"expired, never sent", local(2027, 2, 1, 0, 0), false, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newReminderEnv(t, local(2026, 12, 22, 12, 0))
			version := e.set(t, expires, 7).Reminder.Version
			if tt.sent {
				require.NoError(t, e.svc.MarkReminderSent(t.Context(), user, e.doc.ID, version))
			}
			e.now = tt.now

			card, err := e.svc.Card(t.Context(), user, e.doc.ID)

			require.NoError(t, err)
			require.Equal(t, tt.wantExpired, card.Reminder.Expired)
			require.Equal(t, tt.wantAhead, card.Reminder.Ahead)
		})
	}
}

// The date shown as an example is one the user may type as it is.
func TestService_ExampleExpiry(t *testing.T) {
	tests := []struct {
		name string
		now  time.Time
		want docsbot.Date
	}{
		{"any day", local(2026, 6, 1, 12, 0), day(2027, 12, 31)},
		{"the last day of a year", local(2026, 12, 31, 23, 59), day(2027, 12, 31)},
		{"a new year in the zone, not yet in UTC", time.Date(2026, 12, 31, 19, 30, 0, 0, time.UTC), day(2028, 12, 31)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newReminderEnv(t, tt.now)

			got := e.svc.ExampleExpiry()

			require.Equal(t, tt.want, got)
			parsed, err := e.svc.ParseExpiry(fmt.Sprintf("%02d.%02d.%d", got.Day, got.Month, got.Year))
			require.NoError(t, err)
			require.Equal(t, got, parsed)
		})
	}
}

// An edit takes a new version and reopens a reminder that already fired.
func TestService_SetReminder_editReopens(t *testing.T) {
	e := newReminderEnv(t, local(2026, 12, 22, 12, 0))
	first := e.set(t, day(2027, 1, 31), 7).Reminder
	require.NoError(t, e.svc.MarkReminderSent(t.Context(), user, e.doc.ID, first.Version))

	second := e.set(t, day(2027, 3, 31), 30).Reminder

	require.Greater(t, second.Version, first.Version)
	require.True(t, second.SentAt.IsZero(), "open again")
	require.Len(t, e.rem.Scheduled(), 2, "one job per version")
	reads := e.rem.Calls["Reminder"]
	card, err := e.svc.Card(t.Context(), user, e.doc.ID)
	require.NoError(t, err)
	require.Equal(t, day(2027, 3, 31), card.Reminder.ExpiresOn)
	require.Equal(t, reads+1, e.rem.Calls["Reminder"], "a card reads its reminder once")
}

func TestService_DeleteReminder(t *testing.T) {
	e := newReminderEnv(t, local(2026, 12, 22, 12, 0))
	e.set(t, day(2027, 1, 31), 7)

	for range 2 { // deleting again is no error
		card, err := e.svc.DeleteReminder(t.Context(), user, e.doc.ID)
		require.NoError(t, err)
		require.Nil(t, card.Reminder)
	}
	_, err := e.svc.DeleteReminder(t.Context(), user, "missing")
	require.ErrorIs(t, err, docsbot.ErrNotFound, "the card of a missing document")
}

// The upcoming list starts today in the service zone, soonest first, then by
// document id, at most 10; the catalog counts all of them.
func TestService_UpcomingReminders(t *testing.T) {
	e := newReminderEnv(t, local(2026, 12, 22, 12, 0))
	set := func(doc docsbot.Document, date docsbot.Date) {
		_, err := e.svc.SetReminder(t.Context(), user, doc.ID, date, 0)
		require.NoError(t, err)
	}
	set(e.doc, day(2027, 1, 10))
	expired := e.seed("Истёкший")
	set(expired, day(2026, 12, 25))
	for i := range 11 {
		set(e.seed(fmt.Sprintf("Док %02d", i)), day(2027, 2, 1+i/2))
	}
	foreign := e.repo.Seed(docsbot.Document{UserID: stranger, Status: docsbot.StatusSaved, Title: "Чужой"})
	_, err := e.rem.SetReminder(t.Context(), stranger, docsbot.ReminderPlan{Doc: foreign.ID, ExpiresOn: day(2027, 1, 1), RemindAt: local(2027, 1, 1, 10, 0)})
	require.NoError(t, err)
	// 26.12 in the zone: the expiry of 25.12 is over.
	e.now = time.Date(2026, 12, 25, 19, 30, 0, 0, time.UTC)

	list, err := e.svc.UpcomingReminders(t.Context(), user)

	require.NoError(t, err)
	require.Len(t, list, 10)
	require.Equal(t, "Паспорт", list[0].Title)
	require.Equal(t, day(2027, 1, 10), list[0].ExpiresOn)
	require.True(t, list[0].Ahead)
	require.False(t, list[0].Expired)
	for i := 1; i < len(list); i++ {
		prev, cur := list[i-1], list[i]
		require.True(t, cur.ExpiresOn.After(prev.ExpiresOn) || (cur.ExpiresOn == prev.ExpiresOn && cur.DocID > prev.DocID), "ordered at %d", i)
		require.NotEqual(t, expired.ID, cur.DocID)
	}
	catalog, err := e.svc.Catalog(t.Context(), user)
	require.NoError(t, err)
	require.Equal(t, 12, catalog.Expiries)
	require.Equal(t, 13, catalog.Total(), "an expiry adds no document")
}

// A reminder whose instant is exactly now is not ahead: it is refused, so no
// job is scheduled for the past, and a minute earlier it is accepted.
func TestService_SetReminder_instantEqualToNow(t *testing.T) {
	for _, tt := range []struct {
		name    string
		now     time.Time
		wantErr error
	}{
		{"exactly at the instant", local(2026, 12, 29, 10, 0), docsbot.ErrLeadUnavailable},
		{"a minute before", local(2026, 12, 29, 9, 59), nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := newReminderEnv(t, tt.now)

			_, err := e.svc.SetReminder(t.Context(), user, e.doc.ID, day(2027, 1, 5), 7)

			if tt.wantErr == nil {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, tt.wantErr)
			require.Empty(t, e.rem.Scheduled())
		})
	}
}
