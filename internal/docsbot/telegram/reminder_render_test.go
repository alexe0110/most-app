package telegram

import (
	"strings"
	"testing"
	"time"
	_ "time/tzdata" // Asia/Almaty on machines without a zone database
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// The zone is named from the instant itself: its city when known, else its offset.
func TestZoneShort(t *testing.T) {
	almaty, err := time.LoadLocation("Asia/Almaty")
	require.NoError(t, err)
	at := time.Date(2027, 12, 1, 10, 0, 0, 0, almaty)
	tests := []struct {
		name string
		at   time.Time
		want string
	}{
		{"Almaty", at, "Алматы"},
		{"fixed fallback zone", at.In(time.FixedZone("UTC+5", 5*60*60)), "UTC+5"},
		{"half-hour west", at.In(time.FixedZone("", -(3*3600 + 30*60))), "UTC-3:30"},
		{"UTC", at.UTC(), "UTC+0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, zoneShort(tt.at))
		})
	}
}

// The reminder screen names the document and its dates; whether the user got a
// closed reminder is not known, so it only says that the time has passed.
func TestRenderReminder(t *testing.T) {
	almaty, err := time.LoadLocation("Asia/Almaty")
	require.NoError(t, err)
	const head = "🛡️ <b>Полис &amp; Ко</b>\n\n"
	tests := []struct {
		name string
		mod  func(*docsbot.Reminder)
		want string
	}{
		{"to come", func(r *docsbot.Reminder) { r.Ahead = true },
			head + "<blockquote>📅 <b>Действует до 31.12.2027</b>\n🔔 Напомню 01.12.2027 в 10:00 (Алматы)</blockquote>"},
		{"closed", func(r *docsbot.Reminder) { r.SentAt = r.RemindAt },
			head + "<blockquote>📅 <b>Действует до 31.12.2027</b></blockquote>\n\nВремя напоминания прошло."},
		{"expired", func(r *docsbot.Reminder) { r.Expired = true },
			head + "<blockquote>📅 <b>Срок истёк 31.12.2027</b></blockquote>\n\nВремя напоминания прошло."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := docsbot.Reminder{ExpiresOn: docsbot.Date{Year: 2027, Month: 12, Day: 31}, LeadDays: 30, RemindAt: time.Date(2027, 12, 1, 10, 0, 0, 0, almaty)}
			tt.mod(&r)

			text, kb := renderReminder(docsbot.Card{Doc: docsbot.Document{ID: "d", Title: "Полис & Ко", Category: docsbot.CatInsurance}, Reminder: &r})

			require.Equal(t, tt.want, glyphs(text))
			require.Equal(t, [][]string{{"Изменить дату"}, {"Когда напомнить"}, {"Удалить напоминание"}, {"К документу"}}, labels(kb))
			require.Equal(t, []string{"d:rmd:d", "d:rml:d:20271231", "d:rmx:d", "d:cb:d"}, callbackDatas(kb.InlineKeyboard))
		})
	}
}

// A row is a date and a title. The query gives nothing else to tell equal rows
// apart by, so they are numbered.
func TestRenderUpcoming(t *testing.T) {
	const back = "К категориям"
	due := func(id, title string, y, m, d int) docsbot.UpcomingReminder {
		return docsbot.UpcomingReminder{Reminder: docsbot.Reminder{DocID: docsbot.DocumentID(id), ExpiresOn: docsbot.Date{Year: y, Month: time.Month(m), Day: d}}, Title: title}
	}
	closed := due("c", "Виза", 2027, 1, 2) // already reminded of, its day is still ahead
	closed.SentAt = time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	long := "Договор аренды квартиры на улице Абая"
	tests := []struct {
		name string
		list []docsbot.UpcomingReminder
		text string
		rows [][]string
		data []string
	}{
		{"none", nil, "<b>Ближайших сроков нет</b>", [][]string{{back}}, []string{"d:lb"}},
		{"by date", []docsbot.UpcomingReminder{closed, due("a", "Полис", 2027, 12, 31), due("b", "<b>Полис</b>", 2028, 2, 29)},
			"<b>Ближайшие сроки</b>",
			[][]string{{"02.01.2027 · Виза"}, {"31.12.2027 · Полис"}, {"29.02.2028 · <b>Полис</b>"}, {back}},
			[]string{"d:oc:c:u", "d:oc:a:u", "d:oc:b:u", "d:lb"}},
		{"one title, two dates: the dates tell", []docsbot.UpcomingReminder{due("a", "Полис", 2027, 1, 1), due("b", "Полис", 2027, 1, 2)},
			"<b>Ближайшие сроки</b>", [][]string{{"01.01.2027 · Полис"}, {"02.01.2027 · Полис"}, {back}}, []string{"d:oc:a:u", "d:oc:b:u", "d:lb"}},
		{"one title, one date", []docsbot.UpcomingReminder{due("a", "Полис", 2027, 1, 1), due("b", "ПОЛИС", 2027, 1, 1), due("c", "ВНЖ", 2027, 1, 1)},
			"<b>Ближайшие сроки</b>",
			[][]string{{"01.01.2027 · Полис · №\u00a01"}, {"01.01.2027 · ПОЛИС · №\u00a02"}, {"01.01.2027 · ВНЖ"}, {back}},
			[]string{"d:oc:a:u", "d:oc:b:u", "d:oc:c:u", "d:lb"}},
		{"long titles equal once shortened", []docsbot.UpcomingReminder{due("a", long, 2027, 1, 1), due("b", strings.Replace(long, "квартиры", "офиса", 1), 2027, 1, 1)},
			"<b>Ближайшие сроки</b>",
			[][]string{{"01.01.2027 · Договор…це Абая · №\u00a01"}, {"01.01.2027 · Договор…це Абая · №\u00a02"}, {back}},
			[]string{"d:oc:a:u", "d:oc:b:u", "d:lb"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, kb := renderUpcoming(tt.list)

			require.Equal(t, "📅 "+tt.text, glyphs(text))
			require.Equal(t, tt.rows, labels(kb))
			require.Equal(t, tt.data, callbackDatas(kb.InlineKeyboard))
			for _, row := range tt.rows {
				require.LessOrEqual(t, utf8.RuneCountInString(row[0]), upcomingRunes, row[0])
			}
		})
	}
}

// The choice of leads names the date, and the time and zone of the reminders
// themselves; a lead's button is as wide as a row gets.
func TestRenderLeads(t *testing.T) {
	almaty, err := time.LoadLocation("Asia/Almaty")
	require.NoError(t, err)
	date := docsbot.Date{Year: 2027, Month: 12, Day: 31}
	text, kb := renderLeads("d", date, []docsbot.ReminderOption{
		{LeadDays: 30, At: time.Date(2027, 12, 1, 10, 0, 0, 0, almaty)},
		{LeadDays: 7, At: time.Date(2027, 12, 24, 10, 0, 0, 0, almaty)},
		{LeadDays: 1, At: time.Date(2027, 12, 30, 10, 0, 0, 0, almaty)},
		{LeadDays: 0, At: time.Date(2027, 12, 31, 10, 0, 0, 0, almaty)},
	})
	require.Equal(t, "🔔 <b>Когда напомнить?</b>\nСрок действия — 31.12.2027\nНапомню в 10:00 по Алматы.", glyphs(text))
	want := [][]string{{"За 30 дней · 01.12.2027"}, {"За 7 дней · 24.12.2027"}, {"За 1 день · 30.12.2027"}, {"В день срока · 31.12.2027"}, {btnCancel}}
	require.Equal(t, want, labels(kb))
	for _, row := range want {
		require.LessOrEqual(t, utf8.RuneCountInString(row[0]), 25, row[0])
	}
}
