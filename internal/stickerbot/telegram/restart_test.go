package telegram_test

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// The drafts and title waits live in memory. After a restart every old
// button answers "stale" instead of acting on nothing, and text is ordinary.
func TestRestart_oldButtons(t *testing.T) {
	e := defaultEnv(t)
	const tok = "0123456789abcdef"
	for _, data := range []string{
		"st:e:" + tok + ":0", "st:m:" + tok, "st:g:" + tok + ":4x3", "st:b:" + tok,
		"st:cp:" + tok, "st:del:" + tok,
	} {
		e.press(data)
		require.Contains(t, e.lastToast(), "устарела", data)
	}
	require.Len(t, e.api.all("editMessageReplyMarkup"), 6, "old buttons are cleared")
	require.Empty(t, e.repo.Live(userID))

	e.press("st:p:00000000-0000-0000-0000-000000000000")
	require.Contains(t, e.api.lastText(t).form["text"], "Не нашёл этот пак")
	e.press("st:tc")
	require.Contains(t, e.api.lastText(t).form["text"], "не начинаю")
}

func TestStrangerCannotUseDraft(t *testing.T) {
	e := defaultEnv(t)
	e.photo("ph1", "")
	btn := e.api.last(t, "sendMessage").button(t, "st:e:")

	e.send(strangerPress(btn))
	require.Contains(t, e.lastToast(), "устарела")
	e.press(btn)
	require.Len(t, e.repo.Live(userID), 1, "the owner's tap still works")
}

func TestMalformedData(t *testing.T) {
	e := defaultEnv(t)
	for _, data := range []string{"st:e:x", "st:e:tok:99", "st:g:tok:ax3", "st:zz"} {
		e.press(data)
	}
	require.Len(t, e.api.all("answerCallbackQuery"), 4)
	require.Empty(t, e.api.all("editMessageText"))
}
