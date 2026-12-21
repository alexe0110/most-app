package feedback

import (
	"errors"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"
)

func TestDesk_header(t *testing.T) {
	// A clock outside UTC: the header always says UTC.
	now := time.Date(2026, 11, 18, 14, 6, 40, 0, time.FixedZone("MSK", 3*3600))
	tests := []struct {
		name  string
		from  models.User
		entry Entry
		want  string
	}{
		{
			"everything known", models.User{ID: 100, Username: "ivan_k", LanguageCode: "ru"}, Entry{Context: "settings"},
			"header id=100 user=@ivan_k lang=ru from=settings at=2026-11-18 11:06:40",
		},
		{
			"no username, no language", models.User{ID: 100}, Entry{Context: "settings"},
			"header id=100 user=- lang=- from=settings at=2026-11-18 11:06:40",
		},
		{
			"no context", models.User{ID: 100, Username: "ivan_k", LanguageCode: "ru"}, Entry{Source: "command"},
			"header id=100 user=@ivan_k lang=ru from=- at=2026-11-18 11:06:40",
		},
		{
			"nothing the user typed: names stay out", models.User{ID: 100, FirstName: "Иван", LastName: "К"}, Entry{Context: "x"},
			"header id=100 user=- lang=- from=x at=2026-11-18 11:06:40",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := New(Config{Chat: supportChat, Texts: testTexts, Now: func() time.Time { return now }})

			require.Equal(t, tt.want, d.header(&tt.from, tt.entry))
		})
	}
}

func TestDesk_send(t *testing.T) {
	tests := []struct {
		name        string
		setup       func(*env)
		wantLast    string
		wantCopies  []string
		wantRecords [][]int
		wantTracked []string
	}{
		{
			name: "the header and the copy go and are recorded", setup: func(*env) {},
			wantLast: "100: sent", wantCopies: []string{"-1001<-100:55"},
			wantRecords: [][]int{{headerID, copyID}}, wantTracked: []string{testUser + ":command"},
		},
		{
			name:     "a failed copy keeps the header's link and is not counted as sent",
			setup:    func(e *env) { e.api.copyDown = true },
			wantLast: "100: failed", wantRecords: [][]int{{headerID}},
		},
		{
			name:     "a header that does not reach the chat leaves nothing",
			setup:    func(e *env) { e.api.down["-1001"] = true },
			wantLast: "100: failed",
		},
		{
			name:     "a lost link does not fail a delivered request",
			setup:    func(e *env) { e.store.recordErr = errors.New("db down") },
			wantLast: "100: sent", wantCopies: []string{"-1001<-100:55"}, wantTracked: []string{testUser + ":command"},
		},
		{
			name:     "a desk without a tracker still sends",
			setup:    func(e *env) { e.desk.tracker = nil },
			wantLast: "100: sent", wantCopies: []string{"-1001<-100:55"}, wantRecords: [][]int{{headerID, copyID}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, supportChat)
			tt.setup(e)
			e.start()

			e.message(userText(55, "it does not open"))

			sent := e.api.sent()
			require.Equal(t, tt.wantLast, sent[len(sent)-1])
			require.Equal(t, tt.wantCopies, e.api.copies())
			var records [][]int
			for _, r := range e.store.snapshot() {
				require.Equal(t, supportChat, r.chatID)
				records = append(records, r.ids)
			}
			require.Equal(t, tt.wantRecords, records)
			require.Equal(t, tt.wantTracked, e.tracker.snapshot())
			markups := e.api.of("editMessageReplyMarkup")
			require.Len(t, markups, 1, "the prompt loses its cancel button whatever happens")
		})
	}
}

func TestDesk_sendHeaderNamesTheUserAndTheEntry(t *testing.T) {
	e := newEnv(t, supportChat)
	e.desk.Start(e.ctx, e.bot, userChat, userChat, Entry{Source: "error", Context: "error: load_card"})

	e.message(userText(55, "it does not open"))

	sent := e.api.sent()
	require.Regexp(t, `^-1001: header id=100 user=@ivan_k lang=ru from=error: load_card at=\d{4}-\d\d-\d\d \d\d:\d\d:\d\d$`, sent[1])
	require.Equal(t, []string{testUser + ":error"}, e.tracker.snapshot(), "the bot's source reaches the tracker")
}

func TestDesk_logsHoldNoText(t *testing.T) {
	const secret = "SECRET-CAPTION"
	tests := []struct {
		name string
		do   func(*env)
	}{
		{"text", func(e *env) { e.message(userText(55, secret)) }},
		{"caption", func(e *env) { e.message(userPhoto(55, "", secret)) }},
		{"album", func(e *env) {
			e.message(userPhoto(55, "alb", secret))
			e.message(userPhoto(56, "alb", secret))
		}},
		{"refused voice", func(e *env) { e.message(userVoice(55, "")) }},
		{"failed send", func(e *env) {
			e.api.copyDown = true
			e.message(userText(55, secret))
		}},
		{"failed answer", func(e *env) {
			e.message(userText(55, secret))
			e.api.copyDown = true
			e.desk.Reply(e.ctx, e.bot, staffReply(headerID, secret))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, supportChat)
			e.start()

			tt.do(e)
			e.timer.fire()

			require.NotContains(t, e.logs.String(), secret)
		})
	}
}
