package telegram_test

import (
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

func TestDeleteMyDataWithoutPro(t *testing.T) {
	e := defaultEnv(t)
	e.press("st:wa")
	require.NotContains(t, e.api.lastText(t).form["text"], "Pro")
	e.press("st:wy")
	require.Contains(t, e.api.lastText(t).form["text"], "Удалил твои данные")
}
