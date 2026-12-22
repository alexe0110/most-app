package telegram

import (
	"testing"
	"time"
	_ "time/tzdata" // Asia/Almaty on machines without a zone database
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// The zone is named from the instant itself: its city when known, its offset
// always in the long form.
func TestZoneLabels(t *testing.T) {
	almaty, err := time.LoadLocation("Asia/Almaty")
	require.NoError(t, err)
	at := time.Date(2027, 12, 1, 10, 0, 0, 0, almaty)
	tests := []struct {
		name      string
		at        time.Time
		wantShort string
		wantLong  string
	}{
		{"Almaty", at, "Алматы", "Алматы (UTC+5)"},
		{"fixed fallback zone", at.In(time.FixedZone("UTC+5", 5*60*60)), "UTC+5", "UTC+5"},
		{"half-hour west", at.In(time.FixedZone("", -(3*3600 + 30*60))), "UTC-3:30", "UTC-3:30"},
		{"UTC", at.UTC(), "UTC+0", "UTC+0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.wantShort, zoneShort(tt.at))
			require.Equal(t, tt.wantLong, zoneLong(tt.at))
		})
	}
}

func TestReminderLine(t *testing.T) {
	almaty, err := time.LoadLocation("Asia/Almaty")
	require.NoError(t, err)
	open := &docsbot.Reminder{ExpiresOn: docsbot.Date{Year: 2027, Month: 12, Day: 31}, LeadDays: 30, RemindAt: time.Date(2027, 12, 1, 10, 0, 0, 0, almaty)}
	sent := *open
	sent.SentAt = open.RemindAt
	tests := []struct {
		name string
		r    *docsbot.Reminder
		want string
	}{
		{"none", nil, ""},
		{"to come", open, "⏰ Напомню 01.12.2027 в 10:00 (Алматы)"},
		{"sent", &sent, "⏰ Срок до 31.12.2027"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, reminderLine(tt.r))
		})
	}
}

// Every built reminder label fits its row: the card's date button shares no
// row, but is kept to a shared row's 15 runes; leads and upcoming rows are
// single, up to 25 runes before the title.
func TestReminderLabels_fitTheirRow(t *testing.T) {
	date := docsbot.Date{Year: 2027, Month: 12, Day: 31}
	card := docsbot.Card{Doc: docsbot.Document{ID: "d"}, Reminder: &docsbot.Reminder{ExpiresOn: date}}
	require.Equal(t, 15, utf8.RuneCountInString(reminderButton(card).Text))
	_, kb := renderLeads("d", date, []docsbot.ReminderOption{
		{LeadDays: 30, At: time.Date(2027, 12, 1, 10, 0, 0, 0, time.UTC)},
		{LeadDays: 7, At: time.Date(2027, 12, 24, 10, 0, 0, 0, time.UTC)},
		{LeadDays: 1, At: time.Date(2027, 12, 30, 10, 0, 0, 0, time.UTC)},
		{LeadDays: 0, At: time.Date(2027, 12, 31, 10, 0, 0, 0, time.UTC)},
	})
	want := []string{"За 30 дней · 01.12.2027", "За 7 дней · 24.12.2027", "За 1 день · 30.12.2027", "В день срока · 31.12.2027", btnCancel}
	var got []string
	for _, row := range kb.InlineKeyboard {
		require.Len(t, row, 1)
		require.LessOrEqual(t, utf8.RuneCountInString(row[0].Text), 25, row[0].Text)
		got = append(got, row[0].Text)
	}
	require.Equal(t, want, got)
}
