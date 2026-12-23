package telegram_test

import (
	"errors"
	"strings"
	"testing"
	"time"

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

// A title that will not do is answered with the room it has now, whatever the plan
// was when the bot asked.
func TestRename_badTitleAfterPlanChange(t *testing.T) {
	for _, tt := range []struct {
		name   string
		before bool // Pro when the bot asks
		room   string
	}{{"Pro began", false, "64\u00a0символов"}, {"Pro ended", true, "45\u00a0символов"}} {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			if tt.before {
				e.paid("ch1")
			}
			e.startRename(e.ownPack())
			if tt.before {
				e.now = e.now.Add(stickerbot.ProPeriod + time.Second)
			} else {
				e.paid("ch1")
			}

			e.text(strings.Repeat("я", stickerbot.MaxTitleLen+1))

			require.Equal(t, "Название должно быть от 1 до "+tt.room+". Пришли другое.", e.api.lastText(t).form["text"])
			e.text("Псы")
			require.Contains(t, e.api.lastText(t).form["text"], "Пак будет называться «Псы", "the bot still waits for a title")
		})
	}
}

func TestRename_flow(t *testing.T) {
	e := defaultEnv(t)
	card := e.ownPack()
	p := e.repo.Live(userID)[0]

	prompt := e.startRename(card)
	require.Equal(t, "editMessageText", prompt.method)
	require.Equal(t, "Сейчас пак называется «Коты"+suffix+"». Пришли новое название — до 45\u00a0символов.\n\n"+
		"Без Pro название заканчивается на @"+botName+".", prompt.form["text"])

	e.text("🔥")
	require.Equal(t, prompt.form["text"], e.api.lastText(t).form["text"], "emoji repeat the prompt")
	e.text(strings.Repeat("я", stickerbot.MaxTitleLen+1))
	require.Contains(t, e.api.lastText(t).form["text"], "от 1 до 45\u00a0символов")
	e.text("Псы @" + botName)
	preview := e.api.lastText(t)
	require.Equal(t,
		"Пак будет называться «Псы"+suffix+"».\n\nСейчас: «Коты"+suffix+"».\n\nБез Pro название заканчивается на @"+botName+".",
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
	require.Equal(t, "Сейчас пак называется «Коты"+suffix+"». Пришли новое название — до 64\u00a0символов.", e.startRename(card).form["text"])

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
		require.Contains(t, e.api.lastText(t).form["text"], "Следующий стикер начнёт пак «Псы"+suffix+"»")
		require.Equal(t, "Коты"+suffix, e.repo.Live(userID)[0].Title)
	})
	t.Run("an image after rename", func(t *testing.T) {
		e := defaultEnv(t)
		e.startRename(e.ownPack())
		e.photo("ph2", "")
		e.text("🔥")
		e.confirm()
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
	t.Run("another pack made current keeps the wait", func(t *testing.T) {
		e := defaultEnv(t)
		first := e.ownPack()
		other := e.repo.Live(userID)[0]
		e.ownPack()
		makeCurrent := e.card(other).named(t, "✅ Сделать текущим")
		e.startRename(first)
		e.press(makeCurrent)
		e.text("Псы")
		e.press(e.api.lastText(t).named(t, "Сохранить"))
		require.Equal(t, "Псы"+suffix, e.repo.Live(userID)[0].Title)
	})
	t.Run("a pack made current ends /newpack", func(t *testing.T) {
		e := defaultEnv(t)
		e.ownPack()
		other := e.repo.Live(userID)[0]
		e.ownPack()
		makeCurrent := e.card(other).named(t, "✅ Сделать текущим")
		e.text("/newpack")
		e.press(makeCurrent)
		e.text("Псы")
		require.Contains(t, e.api.lastText(t).form["text"], "Пришли картинку")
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

// Both screens name the title Telegram gave, even if it could not be stored.
func TestRename_sameCurrentTitleOnBothScreens(t *testing.T) {
	e := defaultEnv(t)
	card := e.ownPack()
	e.sets.Sets[e.repo.Live(userID)[0].Name].Title = "Кошки"
	e.repo.Fail("SetPackTitle", errors.New("db down"))

	require.Contains(t, e.startRename(card).form["text"], "Сейчас пак называется «Кошки»")
	e.text("Псы")

	require.Contains(t, e.api.lastText(t).form["text"], "Сейчас: «Кошки».")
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
