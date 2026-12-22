package telegram_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

// mosaic sends a photo, opens the mosaic and picks the smallest grid.
func (e *env) mosaic(fileID string) {
	e.t.Helper()
	e.photo(fileID, "")
	e.press(e.api.last(e.t, "sendMessage").button(e.t, "st:m:"))
	e.press(e.api.last(e.t, "editMessageText").button(e.t, "st:g:"))
}

func TestMosaic(t *testing.T) {
	e := defaultEnv(t)
	e.photo("ph1", "")
	e.press(e.api.last(t, "sendMessage").button(t, "st:m:"))
	offer := e.api.last(t, "editMessageText")
	require.Contains(t, offer.form["text"], "Бесплатных мозаик осталось: 3 из 3")
	tok := strings.TrimPrefix(offer.button(t, "st:g:"), "st:g:")[:16]

	// Back to emoji and forth again: the draft is kept.
	e.press("st:b:" + tok)
	require.Contains(t, e.api.last(t, "editMessageText").form["text"], "Какой эмодзи")
	e.press("st:m:" + tok)
	e.press("st:g:" + tok + ":4x3")

	packs := e.repo.Live(userID)
	require.Len(t, packs, 1)
	require.Equal(t, stickerbot.KindMosaic, packs[0].Kind)
	require.Len(t, e.sets.Set(packs[0].Name).Stickers, 12)
	require.Contains(t, e.api.last(t, "editMessageText").form["text"], "Мозаика 4×3 готова")

	msg := e.api.last(t, "sendMessage")
	require.Equal(t, 3, strings.Count(msg.form["text"], "\n")+1, "three rows")
	var ents []models.MessageEntity
	require.NoError(t, json.Unmarshal([]byte(msg.form["entities"]), &ents))
	require.Len(t, ents, 12)
	require.Equal(t, 9, ents[4].Offset, "second row starts after 4 tiles of 2 units and a newline")

	// The picked size is used up with the draft.
	e.press("st:g:" + tok + ":4x3")
	require.Contains(t, e.lastToast(), "недоступно")
}

func TestMosaicFreeLimitOffersPro(t *testing.T) {
	e := defaultEnv(t)
	for i := range stickerbot.FreeMosaics {
		e.mosaic("ph" + string(rune('a'+i)))
	}
	e.photo("ph9", "")
	e.press(e.api.last(t, "sendMessage").button(t, "st:m:"))
	limit := e.api.last(t, "editMessageText")
	require.Contains(t, limit.form["text"], "Бесплатные мозаики закончились")
	require.Contains(t, limit.data(t), "st:buy")
	e.press(limit.button(t, "st:b:"))
	e.press(e.api.last(t, "editMessageText").button(t, "st:e:"))
	require.Contains(t, e.api.last(t, "editMessageText").form["text"], "Создал пак", "stickers stay free")
}

func TestMosaicWithoutGrid(t *testing.T) {
	e := newEnv(t, fakeConverter(0, 0))
	e.photo("ph1", "")
	e.press(e.api.last(t, "sendMessage").button(t, "st:m:"))
	thin := e.api.last(t, "editMessageText")
	require.Contains(t, thin.form["text"], "слишком вытянутая")
	require.NotEmpty(t, thin.button(t, "st:b:"), "a sticker is still possible")
}

func TestPacks(t *testing.T) {
	e := defaultEnv(t)
	e.text("/packs")
	require.Contains(t, e.api.lastText(t).form["text"], "Паков пока нет")

	e.photo("ph1", "😎")
	e.text("/newpack   Коты  и  собаки ")
	require.Contains(t, e.api.lastText(t).form["text"], "Следующий стикер начнёт пак «Коты и собаки»")
	e.photo("ph2", "🐱")
	packs := e.repo.Live(userID)
	require.Len(t, packs, 2)
	cats := packs[1]
	require.True(t, cats.Current)

	e.text("/packs")
	list := e.api.last(t, "sendMessage")
	require.Equal(t, []string{"st:p:" + string(packs[0].ID), "st:p:" + string(cats.ID)}, sortedData(list.data(t)))
	require.Contains(t, list.markup(t).InlineKeyboard[0][0].Text+list.markup(t).InlineKeyboard[1][0].Text, "✅ Коты и собаки")

	e.press("st:p:" + string(packs[0].ID))
	card := e.api.last(t, "editMessageText")
	require.Contains(t, card.form["text"], "📦 «Мои стикеры»\nСтикеров: 1 из 120.")
	e.press(card.button(t, "st:cur:"))
	require.Contains(t, e.api.last(t, "editMessageText").form["text"], "Теперь новые стикеры попадают в «Мои стикеры»")
	require.True(t, e.repo.Live(userID)[0].Current)

	e.press("st:rm:" + string(cats.ID))
	require.Contains(t, e.api.last(t, "editMessageText").form["text"], "Удалить пак «Коты и собаки»?")
	e.press("st:rmy:" + string(cats.ID))
	require.Contains(t, e.api.last(t, "editMessageText").form["text"], "Удалил пак «Коты и собаки»")
	require.Nil(t, e.sets.Set(cats.Name))
	require.Len(t, e.repo.Live(userID), 1)

	e.press("st:rmy:" + string(cats.ID))
	require.Contains(t, e.api.last(t, "editMessageText").form["text"], "Не нашёл этот пак")
}

func sortedData(d []string) []string {
	out := append([]string(nil), d...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func TestNewPackAsksTitle(t *testing.T) {
	e := defaultEnv(t)
	e.text("/newpack")
	require.Contains(t, e.api.lastText(t).form["text"], "Как назвать")
	e.text(strings.Repeat("я", 65))
	require.Contains(t, e.api.lastText(t).form["text"], "от 1 до 64")
	e.text("Мемы")
	require.Contains(t, e.api.lastText(t).form["text"], "«Мемы»")

	e.text("/newpack")
	e.press(e.api.last(t, "sendMessage").button(t, "st:tc"))
	require.Contains(t, e.api.lastText(t).form["text"], "не начинаю")
	e.text("Другое")
	require.Contains(t, e.api.lastText(t).form["text"], "Пришли картинку", "the title wait is over")

	e.photo("ph1", "😎")
	require.Equal(t, "Мои стикеры @most_stickers_bot", e.repo.Live(userID)[0].Title)
}

func TestImageEndsTitleWait(t *testing.T) {
	e := defaultEnv(t)
	e.text("/newpack")
	e.text(strings.Repeat("🔥", stickerbot.MaxEmoji+1))
	require.Contains(t, e.api.lastText(t).form["text"], "Как назвать")
	e.text("🔥")
	require.Contains(t, e.api.lastText(t).form["text"], "Как назвать")
	require.Empty(t, e.repo.SettingsByUser[userID].NextTitle)
	e.photo("ph1", "")
	e.text("🔥")
	require.Len(t, e.repo.Live(userID), 1)
	require.Equal(t, "Мои стикеры @most_stickers_bot", e.repo.Live(userID)[0].Title)
}

func TestOldTitleCancelDoesNotClearNewTitle(t *testing.T) {
	e := defaultEnv(t)
	e.text("/newpack")
	oldCancel := e.api.last(t, "sendMessage").button(t, "st:tc")
	e.text("/newpack Коты")
	e.press(oldCancel)
	require.Contains(t, e.lastToast(), "недоступно")
	e.photo("ph1", "🔥")
	require.Equal(t, "Коты @"+botName, e.repo.Live(userID)[0].Title)
}

func TestTitleCancelFailureCanBeRetried(t *testing.T) {
	e := defaultEnv(t)
	e.text("/newpack Коты")
	e.text("/newpack")
	cancel := e.api.last(t, "sendMessage").button(t, "st:tc")
	e.repo.Fail("SetNextTitle", errors.New("database unavailable"))
	e.press(cancel)
	require.Equal(t, "Коты", e.repo.SettingsByUser[userID].NextTitle)
	require.Contains(t, e.api.last(t, "editMessageText").data(t), cancel)
	e.repo.Fail("SetNextTitle", nil)
	e.press(cancel)
	e.resetDialogs()
	e.photo("ph1", "🔥")
	require.Equal(t, "Мои стикеры @"+botName, e.repo.Live(userID)[0].Title)
}

func TestLateGridOfferDoesNotOverwriteSticker(t *testing.T) {
	e := defaultEnv(t)
	e.photo("ph1", "")
	ask := e.api.last(t, "sendMessage")
	mosaic, emoji := ask.button(t, "st:m:"), ask.button(t, "st:e:")
	gate := e.repo.Block("MosaicsSince")
	defer gate.Release()
	returned := make(chan error, 1)
	go func() {
		e.press(mosaic)
		returned <- nil
	}()
	gate.RequireEntered(t)
	e.press(emoji)
	require.Contains(t, e.api.lastText(t).form["text"], "Создал пак")
	gate.Release()
	require.NoError(t, stickerbottest.RequireReturn(t, returned))
	require.Contains(t, e.api.lastText(t).form["text"], "Создал пак")
}

func TestImageInvalidatesTitleCancel(t *testing.T) {
	e := defaultEnv(t)
	e.text("/newpack Коты")
	e.text("/newpack")
	cancel := e.api.last(t, "sendMessage").button(t, "st:tc")
	e.photo("ph1", "")
	e.press(cancel)
	require.Contains(t, e.lastToast(), "недоступно")
	e.text("🔥")
	require.Equal(t, "Коты @"+botName, e.repo.Live(userID)[0].Title)
}
