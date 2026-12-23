package telegram_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

func TestRename_saveFails(t *testing.T) {
	limited := &stickerbot.RateLimitedError{RetryAfter: 5e9}
	tests := []struct {
		name  string
		setup func(e *env, p stickerbot.Pack)
		want  string
		retry bool
		back  string // the button when a retry makes no sense
	}{
		{name: "no answer", setup: func(e *env, _ stickerbot.Pack) { e.sets.Fail("SetTitle", context.DeadlineExceeded) }, want: "Что-то пошло не так", retry: true},
		{name: "rate limited", setup: func(e *env, _ stickerbot.Pack) { e.sets.Fail("SetTitle", limited) }, want: "подождать 5\u00a0секунд", retry: true},
		{name: "database down", setup: func(e *env, _ stickerbot.Pack) { e.repo.Fail("Settings", errors.New("db down")) }, want: "Что-то пошло не так", retry: true},
		{name: "set gone", setup: func(e *env, p stickerbot.Pack) { delete(e.sets.Sets, p.Name) }, want: "Не нашёл этот пак", back: "⬅️ К списку"},
		{name: "pack deleted", setup: func(e *env, p stickerbot.Pack) {
			require.NoError(e.t, e.repo.DeletePack(e.t.Context(), userID, p.ID))
		}, want: "Не нашёл этот пак", back: "⬅️ К списку"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			preview := e.previewed(e.ownPack(), "Псы")
			save := preview.named(t, "Сохранить")
			tt.setup(e, e.repo.Live(userID)[0])

			e.press(save)

			failed := e.api.lastText(t)
			require.Contains(t, failed.form["text"], tt.want)
			if !tt.retry {
				require.NotEmpty(t, failed.named(t, tt.back))
				e.press(save)
				require.Contains(t, e.lastToast(), "недоступно")
				return
			}
			require.Equal(t, preview.data(t), failed.data(t), "the same buttons come back")
			e.sets.Fail("SetTitle", nil)
			e.repo.Fail("Settings", nil)
			e.press(save)
			require.Equal(t, "Псы"+suffix, e.repo.Live(userID)[0].Title)
		})
	}
}

// A refused title is not offered again: the bot waits for another one, unless
// the user has started something else since the preview.
func TestRename_titleRefused(t *testing.T) {
	const refused = "Telegram не принял это название, оно осталось прежним."
	tests := []struct {
		name  string
		since func(e *env) // between the preview and the tap
		while func(e *env) // while Telegram has the new title, may be nil
		next  string       // the answer to the next text if the user moved on
	}{
		{name: "asks for another", since: func(*env) {}},
		{name: "after /newpack", since: func(e *env) { e.text("/newpack") }, next: "Следующий стикер начнёт пак «Ежи"},
		{name: "after an image", since: func(e *env) { e.photo("ph2", "") }, next: "Это не эмодзи"},
		{name: "after an album", since: func(e *env) { e.album("g", 1, 2) }, next: "Это не эмодзи"},
		{name: "support started", since: func(*env) {}, while: func(e *env) { e.text("/feedback") }, next: "Пришли картинку"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			save := e.previewed(e.ownPack(), "Псы").named(t, "Сохранить")
			tt.since(e)
			e.sets.Fail("SetTitle", stickerbot.ErrRejected)
			gate := e.sets.Block("SetTitle")
			returned := make(chan error, 1)
			go func() {
				e.press(save)
				returned <- nil
			}()
			gate.RequireEntered(t)
			if tt.while != nil {
				tt.while(e)
			}
			gate.Release()
			require.NoError(t, awaitReturn(t, returned))

			failed := e.api.lastText(t)
			e.press(save)
			require.Contains(t, e.lastToast(), "недоступно")
			require.Equal(t, 1, e.sets.Count("SetTitle"))
			e.sets.Fail("SetTitle", nil)
			if tt.next != "" {
				require.Equal(t, refused, failed.form["text"], "it does not wait for a title")
				require.NotEmpty(t, failed.named(t, "⬅️ К паку"))
				e.text("Ежи")
				require.Contains(t, e.api.lastText(t).form["text"], tt.next)
				return
			}
			require.Equal(t, refused+" Пришли другое.", failed.form["text"])
			require.NotEmpty(t, failed.named(t, "Отмена"))
			e.text("🔥")
			require.Contains(t, e.api.lastText(t).form["text"], "Сейчас пак называется «Коты"+suffix+"». Пришли новое название — до 45\u00a0символов.")
			e.text("Ежи")
			e.press(e.api.lastText(t).named(t, "Сохранить"))
			require.Equal(t, "Ежи"+suffix, e.repo.Live(userID)[0].Title)
		})
	}
}

func TestRename_previewFails(t *testing.T) {
	tests := []struct {
		name  string
		setup func(e *env, id stickerbot.PackID)
		want  string
		back  string // empty: the bot waits for the title again
	}{
		{"database down", func(e *env, _ stickerbot.PackID) { e.repo.Fail("Settings", errors.New("db down")) }, "Что-то пошло не так", ""},
		{"pack deleted", func(e *env, id stickerbot.PackID) {
			require.NoError(e.t, e.repo.DeletePack(e.t.Context(), userID, id))
		}, "Не нашёл этот пак", "⬅️ К списку"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			e.startRename(e.ownPack())
			tt.setup(e, e.repo.Live(userID)[0].ID)
			e.text("Псы")
			failed := e.api.lastText(t)
			require.Contains(t, failed.form["text"], tt.want)
			if tt.back != "" {
				require.NotEmpty(t, failed.named(t, tt.back))
				return
			}
			require.NotEmpty(t, failed.named(t, "Отмена"))
			e.repo.Fail("Settings", nil)
			e.text("Псы")
			require.Contains(t, e.api.lastText(t).form["text"], "Пак будет называться «Псы"+suffix+"»")
		})
	}
}

func TestRename_resultShownWhenEditFails(t *testing.T) {
	e := defaultEnv(t)
	save := e.previewed(e.ownPack(), "Псы").named(t, "Сохранить")
	e.api.script("editMessageText", serverError())

	e.press(save)

	shown := e.api.lastText(t)
	require.Equal(t, "sendMessage", shown.method)
	require.Contains(t, shown.form["text"], "Теперь пак называется")
	require.Equal(t, 1, e.sets.Count("SetTitle"), "never repeated for the message")
}

// A user who blocked the bot after the tap still gets the rename, once.
func TestRename_userBlockedTheBot(t *testing.T) {
	e := defaultEnv(t)
	save := e.previewed(e.ownPack(), "Псы").named(t, "Сохранить")
	blocked := answer{code: http.StatusForbidden, desc: "Forbidden: bot was blocked by the user"}
	e.api.script("editMessageText", blocked)
	sent := len(e.api.all("sendMessage"))

	e.press(save)

	require.Len(t, e.api.all("sendMessage"), sent, "no message after the refused edit")
	require.Equal(t, 1, e.sets.Count("SetTitle"))
	require.Equal(t, "Псы"+suffix, e.repo.Live(userID)[0].Title)
}
