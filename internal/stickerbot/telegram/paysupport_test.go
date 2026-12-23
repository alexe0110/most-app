package telegram_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

const (
	payPrompt = "Опиши, что случилось с оплатой"
	payStale  = "Список платежей устарел"
)

// payments gives the user an old and a new Pro charge, and another user one
// of their own.
func payments(t *testing.T, e *env) {
	t.Helper()
	seedPaid(t, e, "ch-old", e.now.Add(-40*24*time.Hour))
	seedPaid(t, e, "ch-new", e.now)
	_, err := e.repo.AddPayment(t.Context(), stickerbot.Payment{
		User: "user-2", TgUserID: 200, ChargeID: "ch-other", Product: stickerbot.ProProduct, Amount: stickerbot.ProPrice,
	}, stickerbot.ProPeriod, e.now)
	require.NoError(t, err)
}

// picker opens /paysupport and returns the data of its buttons.
func picker(t *testing.T, e *env) []string {
	t.Helper()
	e.text("/paysupport")
	pick := e.api.last(t, "sendMessage")
	require.Contains(t, pick.form["text"], "О каком платеже пишешь?")
	return pick.data(t)
}

// Without payments to pick, /paysupport asks to write at once; support stays
// open when the payments cannot be read.
func TestPaySupport_straightToPrompt(t *testing.T) {
	tests := []struct {
		name       string
		readFails  bool
		wantSource string
		album      bool
	}{
		{name: "no payments", wantSource: "Источник: команда /paysupport; платежей нет"},
		{name: "an album, as one request", album: true, wantSource: "Источник: команда /paysupport; платежей нет"},
		{name: "payments not read", readFails: true, wantSource: "Источник: команда /paysupport; платежи не прочитались"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			if tt.readFails {
				seedPaid(t, e, "ch1", e.now)
				e.repo.Fail("Receipts", errors.New("db down"))
			}

			e.text("/paysupport")
			prompt := e.api.last(t, "sendMessage")
			require.Contains(t, prompt.form["text"], payPrompt)
			require.Equal(t, []string{"st:fbx"}, prompt.data(t))
			wantCopy := "-1001<-100:55"
			if tt.album {
				e.send(userMessage(61, withPhoto("g1")))
				e.send(userMessage(62, withPhoto("g1")))
				e.timer.fire()
				wantCopy = "-1001<-100:[61,62]"
			} else {
				e.send(userMessage(55, withPhoto("")))
			}

			require.Equal(t, []string{wantCopy}, e.copies())
			require.Contains(t, e.header(), tt.wantSource)
			require.NotContains(t, e.header(), "ch1")
			require.Contains(t, e.api.lastText(t).form["text"], thanks)
		})
	}
}

// The header carries only the picked payment of the payer, as the database
// has it now.
func TestPaySupport_pick(t *testing.T) {
	tests := []struct {
		name      string
		button    int  // in the picker: the payments newest first, then "without a payment"
		readFails bool // the first press fails to read the payment, the second one reads it
		want      []string
		without   []string
	}{
		{
			name: "the newest", button: 0,
			want: []string{
				"Источник: команда /paysupport", "Платёж: pro30, 99\u00a0⭐, оплачен 13.12.2026",
				"Статус: Pro до 12.01.2027", "Charge id: ch-new",
			},
			without: []string{"ch-old", "ch-other"},
		},
		{
			name: "a press again after a failed read", button: 0, readFails: true,
			want:    []string{"Платёж: pro30, 99\u00a0⭐, оплачен 13.12.2026", "Charge id: ch-new"},
			without: []string{"ch-old", "ch-other"},
		},
		{
			name: "an older one", button: 1,
			want:    []string{"оплачен 03.11.2026", "Статус: Pro до 03.12.2026", "Charge id: ch-old"},
			without: []string{"ch-new", "ch-other"},
		},
		{
			name: "without a payment", button: 2,
			want:    []string{"Источник: команда /paysupport; без привязки к платежу"},
			without: []string{"Charge id", "ch-"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			payments(t, e)
			buttons := picker(t, e)
			require.Len(t, buttons, 4, "two payments, without one, cancel: %v", buttons)
			require.Equal(t, "st:fbx", buttons[3])
			if tt.readFails {
				e.repo.Fail("Receipt", errors.New("db down"))
				e.press(buttons[tt.button])
				require.Contains(t, e.lastToast(), "Что-то пошло не так")
				e.repo.Fail("Receipt", nil)
			}

			e.press(buttons[tt.button])
			require.Contains(t, e.api.last(t, "sendMessage").form["text"], payPrompt)
			e.send(userMessage(55, withText("звёзды списались")))

			header := e.header()
			for _, w := range tt.want {
				require.Contains(t, header, w)
			}
			for _, w := range tt.without {
				require.NotContains(t, header, w)
			}
			require.Equal(t, []string{"-1001<-100:55"}, e.copies())
		})
	}
}

func TestPaySupport_pickLabels(t *testing.T) {
	e := defaultEnv(t)
	payments(t, e)
	e.text("/paysupport")

	var labels []string
	for _, row := range e.api.last(t, "sendMessage").markup(t).InlineKeyboard {
		labels = append(labels, row[0].Text)
	}

	require.Equal(t, []string{"Pro · 99\u00a0⭐ · 13.12.2026", "Pro · 99\u00a0⭐ · 03.11.2026", "Без привязки к платежу", "Отмена"}, labels)
}

// A button of a pick that is not the presser's, gone or out of date starts
// nothing: the user is told to send /paysupport again.
func TestPaySupport_pickRefused(t *testing.T) {
	tests := []struct {
		name    string
		press   func(e *env, buttons []string)
		prompts int // payment prompts sent on the way
		copies  int // requests the next message becomes: a press that armed the mode before
	}{
		{name: "a double tap: the second press is stale, the first one's mode stays", prompts: 1, copies: 1, press: func(e *env, b []string) {
			e.press(b[0])
			e.press(b[0])
		}},
		{name: "the picker of an earlier /paysupport", press: func(e *env, b []string) {
			e.text("/paysupport")
			e.press(b[0])
		}},
		{name: "a press that is not a number", press: func(e *env, b []string) { e.press(strings.TrimSuffix(b[0], "0") + "x") }},
		{name: "a negative index", press: func(e *env, b []string) { e.press(strings.TrimSuffix(b[0], "0") + "-1") }},
		{name: "no index", press: func(e *env, b []string) { e.press(strings.TrimSuffix(b[0], ":0")) }},
		{name: "another user's press", press: func(e *env, b []string) { e.send(strangerPress(b[0])) }},
		{name: "an index out of the pick", press: func(e *env, b []string) { e.press(strings.TrimSuffix(b[0], "0") + "7") }},
		{name: "a pick that is gone", press: func(e *env, _ []string) { e.press("st:ps:0123456789abcdef:0") }},
		{name: "a second press", prompts: 1, press: func(e *env, b []string) {
			e.press(b[0])
			e.press("st:fbx") // out of the mode the first press armed
			e.press(b[1])
		}},
		{name: "a payment unlinked since", press: func(e *env, b []string) {
			require.NoError(e.t, e.repo.DeleteUserData(e.t.Context(), userID))
			e.press(b[0])
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			payments(t, e)
			buttons := picker(t, e)
			prompts := strings.Count(strings.Join(e.sentTo(userTg), "\n"), payPrompt)

			tt.press(e, buttons)
			e.send(userMessage(55, withText("привет")))

			require.Contains(t, e.lastToast(), payStale)
			require.Equal(t, prompts+tt.prompts, strings.Count(strings.Join(e.sentTo(userTg), "\n"), payPrompt))
			require.Len(t, e.copies(), tt.copies)
		})
	}
}
