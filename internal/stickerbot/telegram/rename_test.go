package telegram_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

const suffix = " @" + botName

// ownPack makes the user a sticker pack «Коты» and opens its card from
// the second page of /packs.
func (e *env) ownPack() call {
	e.t.Helper()
	e.text("/newpack Коты")
	e.photo("ph", "😎")
	live := e.repo.Live(userID)
	return e.card(live[len(live)-1])
}

func (e *env) card(p stickerbot.Pack) call {
	e.t.Helper()
	e.press("st:p:" + string(p.ID) + ":s2")
	return e.api.lastText(e.t)
}

// startRename presses the card's button and returns the prompt.
func (e *env) startRename(card call) call {
	e.t.Helper()
	e.press(card.named(e.t, "✏️ Переименовать"))
	return e.api.lastText(e.t)
}

// previewed renames up to the preview.
func (e *env) previewed(card call, typed string) call {
	e.t.Helper()
	e.startRename(card)
	e.text(typed)
	return e.api.lastText(e.t)
}

func TestRename_flow(t *testing.T) {
	e := defaultEnv(t)
	card := e.ownPack()
	p := e.repo.Live(userID)[0]

	prompt := e.startRename(card)
	require.Equal(t, "editMessageText", prompt.method)
	require.Contains(t, prompt.form["text"], "Сейчас пак называется «Коты"+suffix+"»")

	e.text("🔥")
	require.Equal(t, prompt.form["text"], e.api.lastText(t).form["text"], "emoji repeat the prompt")
	e.text(strings.Repeat("я", stickerbot.MaxTitleLen+1))
	require.Contains(t, e.api.lastText(t).form["text"], "от 1 до 64")
	e.text("Псы @" + botName)
	preview := e.api.lastText(t)
	require.Equal(t,
		"Пак будет называться «Псы"+suffix+"».\n\nСейчас: «Коты"+suffix+"».\n\nБез Pro в конце названия остаётся @"+botName+".",
		preview.form["text"])
	require.Equal(t, "Коты"+suffix, e.sets.Set(p.Name).Title, "nothing changes before the confirmation")

	save := preview.named(t, "Сохранить")
	e.press(save)
	done := e.api.lastText(t)
	require.Contains(t, done.form["text"], "Теперь пак называется «Псы"+suffix+"»")
	require.Equal(t, card.data(t), done.data(t), "the card is back, with the same page")
	require.Equal(t, "Псы"+suffix, e.sets.Set(p.Name).Title)
	p.Title = "Псы" + suffix
	require.Equal(t, []stickerbot.Pack{p}, e.repo.Live(userID), "only the title changed")

	e.press(save)
	require.Contains(t, e.lastToast(), "недоступно")
	require.Equal(t, 1, e.sets.Count("SetTitle"))
}

func TestRename_withPro(t *testing.T) {
	e := defaultEnv(t)
	card := e.ownPack()
	e.paid("ch-1")

	preview := e.previewed(card, "Коты")

	require.Equal(t, "Пак будет называться «Коты».\n\nСейчас: «Коты"+suffix+"».", preview.form["text"])
	e.press(preview.named(t, "Сохранить"))
	require.Equal(t, "Коты", e.repo.Live(userID)[0].Title)
}

func TestRename_mosaic(t *testing.T) {
	e := defaultEnv(t)
	m := e.ownMosaic(stickerbot.Grid{Cols: 3, Rows: 2})
	preview := e.previewed(e.card(m), "Закат")
	e.press(preview.named(t, "Сохранить"))
	require.Equal(t, "Закат"+suffix, e.repo.Live(userID)[0].Title)
}

func TestRename_sameTitle(t *testing.T) {
	e := defaultEnv(t)
	said := e.previewed(e.ownPack(), "Коты")
	require.Contains(t, said.form["text"], "уже так называется")
	require.NotEmpty(t, said.named(t, "⬅️ К паку"))
	require.Zero(t, e.sets.Count("SetTitle"))
}

func TestRename_cancel(t *testing.T) {
	for _, tt := range []struct {
		name  string
		start func(e *env, card call) call
	}{
		{"prompt", (*env).startRename},
		{"preview", func(e *env, card call) call { return e.previewed(card, "Псы") }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			card := e.ownPack()
			e.text("/newpack Следующий")
			screen := tt.start(e, card)

			e.press(screen.named(t, "Отмена"))

			back := e.api.lastText(t)
			require.Equal(t, card.form["text"], back.form["text"])
			require.Equal(t, card.data(t), back.data(t))
			require.Equal(t, "Следующий", e.repo.SettingsByUser[userID].NextTitle, "/newpack is not cancelled")
			require.Equal(t, 1, e.repo.Count("SetNextTitle")-1, "nor written")
			if save := screen.named(t, "Сохранить"); save != "" {
				e.press(save)
				require.Contains(t, e.lastToast(), "недоступно")
			}
			e.text("Псы")
			require.Contains(t, e.api.lastText(t).form["text"], "Пришли картинку", "the text is ordinary")
			require.Zero(t, e.sets.Count("SetTitle"))
		})
	}
}

// One title is waited for at a time, and each button acts on its own request.
func TestRename_waits(t *testing.T) {
	t.Run("rename after /newpack", func(t *testing.T) {
		e := defaultEnv(t)
		card := e.ownPack()
		e.text("/newpack Следующий")
		e.text("/newpack")
		old := e.api.lastText(t).named(t, "Отмена")
		e.startRename(card)
		e.press(old)
		require.Contains(t, e.lastToast(), "недоступно")
		e.text("Псы")
		e.press(e.api.lastText(t).named(t, "Сохранить"))
		require.Equal(t, "Псы"+suffix, e.repo.Live(userID)[0].Title)
		require.Equal(t, "Следующий", e.repo.SettingsByUser[userID].NextTitle)
	})
	t.Run("/newpack after rename", func(t *testing.T) {
		e := defaultEnv(t)
		old := e.startRename(e.ownPack()).named(t, "Отмена")
		e.text("/newpack")
		e.press(old)
		require.Contains(t, e.lastToast(), "недоступно")
		e.text("Псы")
		require.Contains(t, e.api.lastText(t).form["text"], "Следующий стикер начнёт пак «Псы»")
		require.Equal(t, "Коты"+suffix, e.repo.Live(userID)[0].Title)
	})
	t.Run("an image after rename", func(t *testing.T) {
		e := defaultEnv(t)
		e.startRename(e.ownPack())
		e.photo("ph2", "")
		e.text("🔥")
		require.Contains(t, e.api.lastText(t).form["text"], "Добавил в пак")
	})
	t.Run("rename after an image", func(t *testing.T) {
		e := defaultEnv(t)
		card := e.ownPack()
		e.photo("ph2", "")
		pick := e.api.lastText(t).button(t, "st:e:")
		e.startRename(card)
		e.press(pick)
		require.Contains(t, e.lastToast(), "недоступно")
	})
	t.Run("/start after rename", func(t *testing.T) {
		e := defaultEnv(t)
		e.startRename(e.ownPack())
		e.text("/start")
		e.text("Псы")
		require.Contains(t, e.api.lastText(t).form["text"], "Пришли картинку")
	})
	t.Run("a newer preview replaces the older", func(t *testing.T) {
		e := defaultEnv(t)
		card := e.ownPack()
		old := e.previewed(card, "Псы").named(t, "Сохранить")
		preview := e.previewed(card, "Ежи")
		e.press(old)
		require.Contains(t, e.lastToast(), "недоступно")
		e.press(preview.named(t, "Сохранить"))
		require.Equal(t, "Ежи"+suffix, e.repo.Live(userID)[0].Title)
	})
	t.Run("/feedback after rename", func(t *testing.T) {
		e := defaultEnv(t)
		e.startRename(e.ownPack())
		e.text("/feedback")
		e.text("Псы")
		require.Empty(t, e.api.lastText(t).named(t, "Сохранить"), "the text went to support")
	})
	t.Run("a sticker keeps the wait", func(t *testing.T) {
		e := defaultEnv(t)
		e.startRename(e.ownPack())
		e.sticker(models.Sticker{FileID: "f", SetName: "someone_else"})
		e.text("Псы")
		require.NotEmpty(t, e.api.lastText(t).named(t, "Сохранить"))
	})
	t.Run("deleted data during the wait", func(t *testing.T) {
		e := defaultEnv(t)
		e.startRename(e.ownPack())
		e.press("st:wy")
		e.text("Псы")
		require.Empty(t, e.api.lastText(t).named(t, "Сохранить"))
	})
	t.Run("deleted data", func(t *testing.T) {
		e := defaultEnv(t)
		save := e.previewed(e.ownPack(), "Псы").named(t, "Сохранить")
		e.press("st:wy")
		e.press(save)
		require.Contains(t, e.lastToast(), "недоступно")
	})
}

func TestRename_stranger(t *testing.T) {
	e := defaultEnv(t)
	save := e.previewed(e.ownPack(), "Псы").named(t, "Сохранить")
	e.b.ProcessUpdate(tg.ContextWithUserID(t.Context(), "user-2"), strangerPress(save))
	require.Contains(t, e.lastToast(), "недоступно")
	e.press(save)
	require.Equal(t, "Псы"+suffix, e.repo.Live(userID)[0].Title, "the owner's tap still works")
}

func TestRename_saveFails(t *testing.T) {
	limited := &stickerbot.RateLimitedError{RetryAfter: 5e9}
	tests := []struct {
		name  string
		setup func(e *env, p stickerbot.Pack)
		want  string
		retry bool
		back  string // the button when a retry makes no sense
	}{
		{name: "refused", setup: func(e *env, _ stickerbot.Pack) { e.sets.Fail("SetTitle", stickerbot.ErrRejected) }, want: "Что-то пошло не так", retry: true},
		{name: "no answer", setup: func(e *env, _ stickerbot.Pack) { e.sets.Fail("SetTitle", context.DeadlineExceeded) }, want: "Что-то пошло не так", retry: true},
		{name: "rate limited", setup: func(e *env, _ stickerbot.Pack) { e.sets.Fail("SetTitle", limited) }, want: "подождать 5 с", retry: true},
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

func TestRename_proChangedAfterPreview(t *testing.T) {
	e := defaultEnv(t)
	save := e.previewed(e.ownPack(), "Псы").named(t, "Сохранить")
	e.paid("ch-1")

	e.press(save)

	again := e.api.lastText(t)
	require.Contains(t, again.form["text"], "Проверь его ещё раз")
	require.Contains(t, again.form["text"], "Пак будет называться «Псы».")
	require.Zero(t, e.sets.Count("SetTitle"))
	e.press(save)
	require.Contains(t, e.lastToast(), "недоступно", "the old preview cannot save the new title")
	e.press(again.named(t, "Сохранить"))
	require.Equal(t, "Псы", e.repo.Live(userID)[0].Title)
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

func TestRename_previewFails(t *testing.T) {
	tests := []struct {
		name  string
		setup func(e *env, id stickerbot.PackID)
		want  string
		back  string
	}{
		{"database down", func(e *env, _ stickerbot.PackID) { e.repo.Fail("Settings", errors.New("db down")) }, "Что-то пошло не так", "⬅️ К паку"},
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
			require.NotEmpty(t, failed.named(t, tt.back))
		})
	}
}

// Titles go to Telegram and back to the chat as typed, never as markup.
func TestRename_markupIsPlainText(t *testing.T) {
	e := defaultEnv(t)
	const typed = `<a href="x">*Псы*</a> &`
	preview := e.previewed(e.ownPack(), typed)
	require.Contains(t, preview.form["text"], "«"+typed+suffix+"»")
	require.Empty(t, preview.form["parse_mode"])

	e.press(preview.named(t, "Сохранить"))

	done := e.api.lastText(t)
	require.Contains(t, done.form["text"], "«"+typed+suffix+"»")
	require.Empty(t, done.form["parse_mode"])
	require.Equal(t, typed+suffix, e.repo.Live(userID)[0].Title)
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
