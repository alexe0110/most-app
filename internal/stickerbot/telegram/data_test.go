package telegram_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

func TestDeleteMyData(t *testing.T) {
	e := defaultEnv(t)
	e.photo("ph1", "😎")
	e.paid("ch-wipe")
	pack := e.repo.Live(userID)[0].Name
	until := e.repo.SettingsByUser[userID].ProUntil
	e.photo("ph2", "") // a draft waiting for its emoji
	draftBtn := e.api.last(t, "sendMessage").button(t, "st:e:")

	e.text("/help")
	help := e.api.last(t, "sendMessage")
	require.Contains(t, help.form["text"], "Что я умею")
	e.press(help.button(t, "st:wa"))
	ask := e.api.lastText(t)
	require.Contains(t, ask.form["text"], "Удалить твои данные")
	require.Contains(t, ask.form["text"], "Pro до "+until.Format("02.01.2006"))

	e.press(ask.button(t, "st:wn"))
	require.Equal(t, "Хорошо, ничего не удаляю.", e.api.lastText(t).form["text"])
	require.Len(t, e.repo.Live(userID), 1)

	e.press(ask.button(t, "st:wy"))
	require.Contains(t, e.api.lastText(t).form["text"], "Удалил твои данные")
	require.Empty(t, e.repo.Live(userID))
	require.Equal(t, stickerbot.Settings{}, e.repo.SettingsByUser[userID])
	require.Empty(t, e.repo.PaymentsByCharge["ch-wipe"].User, "payment kept, unlinked")
	require.NotNil(t, e.sets.Set(pack), "the pack stays in Telegram")

	e.press(draftBtn)
	require.Contains(t, e.lastToast(), "устарела", "drafts are forgotten too")
}

// What was paid for and would be lost is named before it is.
func TestDeleteMyData_namesPurchases(t *testing.T) {
	const (
		pro     = "⭐ Pro до 12.01.2027 тоже пропадёт."
		paid    = "🧩 Купленные мозаики пропадут: 5."
		pending = "⏳ Ещё не проверил, создались ли мозаики: 1. Если удалить данные сейчас, об итоге не напишу."
	)
	unsettled := func(e *env) { e.abandon(userID, userTg) }
	tests := []struct {
		name  string
		setup func(*env)
		names []string
	}{
		{"nothing", func(*env) {}, nil},
		{"mosaics", func(e *env) { e.paidFive("ch1") }, []string{paid}},
		{"an unsettled mosaic", unsettled, []string{pending}},
		{"everything", func(e *env) { unsettled(e); e.paidFive("ch1"); e.paid("ch2") }, []string{pro, paid, pending}},
		{"refunded mosaics", func(e *env) { e.paidFive("five"); e.send(refunded("five")) }, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			tt.setup(e)

			e.press("st:wa")

			ask := e.api.lastText(t)
			_, named, _ := strings.Cut(ask.form["text"], "Данные в других ботах Most не трогаю.")
			require.Equal(t, strings.Join(append([]string{""}, tt.names...), "\n\n"), named)
			require.True(t, strings.HasPrefix(ask.form["text"], "Удалить твои данные"))
			e.press(ask.button(t, "st:wy"))
			require.Contains(t, e.api.lastText(t).form["text"], "Удалил твои данные", "asked once")
		})
	}
}

// Only what the question named is deleted by its button: if something else would
// go by then, the question comes again with it.
func TestDeleteMyData_asksAgain(t *testing.T) {
	const again = "Пока ничего не удалил: проверь, что пропадёт, и подтверди ещё раз.\n\nУдалить твои данные"
	tests := []struct {
		name          string
		before, since func(*env) // the question
		old           bool       // the button is from a message that did not carry what it named
		names         string     // "" for nothing
	}{
		{name: "mosaics bought", since: func(e *env) { e.paidFive("ch1") }, names: "мозаики пропадут: 5."},
		{name: "Pro bought", since: func(e *env) { e.paid("ch1") }, names: "Pro до 12.01.2027"},
		{
			name: "Pro extended", before: func(e *env) { e.paid("ch1") }, since: func(e *env) { e.paid("ch2") },
			names: "Pro до 11.02.2027",
		},
		{
			name: "a purchased one unsettled", before: func(e *env) { e.useUpFree(); e.paidFive("ch1") },
			since: (*env).unsettledPaid, names: "мозаики пропадут: 4.\n\n⏳",
		},
		{name: "an old button", before: func(e *env) { e.paidFive("ch1") }, since: func(*env) {}, old: true, names: "мозаики пропадут: 5."},
		{name: "everything refunded", before: func(e *env) { e.paidFive("ch1") }, since: func(e *env) { e.send(refunded("ch1")) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			e.photo("ph1", "😎")
			if tt.before != nil {
				tt.before(e)
			}
			e.press("st:wa")
			yes := e.api.lastText(t).button(t, "st:wy")
			if tt.old {
				yes = "st:wy"
			}
			tt.since(e)

			e.press(yes)

			ask := e.api.lastText(t)
			require.True(t, strings.HasPrefix(ask.form["text"], again), ask.form["text"])
			require.Contains(t, ask.form["text"], tt.names)
			require.Equal(t, tt.names == "", strings.HasSuffix(ask.form["text"], "Данные в других ботах Most не трогаю."))
			require.NotEmpty(t, e.repo.Live(userID))
			require.Zero(t, e.repo.Count("DeleteUserData"))

			e.press(ask.button(t, "st:wy"))
			require.Contains(t, e.api.lastText(t).form["text"], "Удалил твои данные")
			require.Empty(t, e.repo.Live(userID))
		})
	}
}

// Data the bot never wrote deletes nothing.
func TestDeleteMyData_badButton(t *testing.T) {
	for _, data := range []string{"st:wy:", "st:wy:0:0", "st:wy:0:0:x", "st:wy0:0:0", "st:wy:0:0:0:0"} {
		t.Run(data, func(t *testing.T) {
			e := defaultEnv(t)
			e.press(data)
			require.Zero(t, e.repo.Count("DeleteUserData"))
			require.Len(t, e.api.all("answerCallbackQuery"), 1)
		})
	}
}

func TestDeleteMyDataWithoutPro(t *testing.T) {
	e := defaultEnv(t)
	e.press("st:wa")
	require.NotContains(t, e.api.lastText(t).form["text"], "Pro")
	e.press("st:wy")
	require.Contains(t, e.api.lastText(t).form["text"], "Удалил твои данные")
}
