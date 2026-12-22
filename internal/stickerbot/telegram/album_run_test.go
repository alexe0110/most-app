package telegram_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// ready collects an album of n photos and returns the first emoji's button.
func (e *env) ready(n int) string {
	e.album("g", 1, n)
	return e.api.lastText(e.t).button(e.t, "st:ae:")
}

func TestAlbumResult(t *testing.T) {
	boom := errors.New("boom")
	fail := func(err error) func() error { return func() error { return err } }
	tests := []struct {
		name  string
		setup func(e albumEnv)
		want  []string // parts of the result
		not   []string
		retry []string // files «Повторить» renders; nil: no such button
		sizes []int    // of the packs in the end, after the retry
	}{
		{
			name: "all", setup: func(albumEnv) {},
			want: []string{"✅ Добавил 4 стикера в пак «Мои стикеры».", "Пак «Мои стикеры» новый"}, not: []string{"Повторить", "Не дошла"}, sizes: []int{4},
		},
		{
			name: "one is not an image", setup: func(e albumEnv) { e.conv.On("f2", fail(stickerbot.ErrUnsupportedImage)) },
			want: []string{"Добавил 3 из 4 в пак", "Не смог прочитать: 1."}, not: []string{"✅", "Повторить"}, sizes: []int{3},
		},
		{
			name: "files that never fit", setup: func(e albumEnv) {
				e.conv.On("f1", fail(stickerbot.ErrImageTooLarge))
				e.conv.On("f2", fail(stickerbot.ErrFileTooLarge))
			},
			want: []string{"Добавил 2 из 4", "Больше 25 мегапикселей: 1.", "Больше 20 МБ: 1."}, not: []string{"Повторить"}, sizes: []int{2},
		},
		{
			name: "a failure in between", setup: func(e albumEnv) {
				e.conv.On("f1", fail(stickerbot.ErrUnsupportedImage))
				e.conv.On("f3", fail(boom))
			},
			want: []string{"Добавил 2 из 4", "Не добавил из-за сбоя: 1.", "Не смог прочитать: 1.", "«Повторить» попробует ещё раз: 1 картинку."}, retry: []string{"f3"}, sizes: []int{3},
		},
		{
			name: "two failures in a row", setup: func(e albumEnv) { e.conv.On("f2", fail(boom)); e.conv.On("f3", fail(boom)) },
			want: []string{"Добавил 1 из 4", "из-за сбоя: 2.", "Не дошла очередь: 1. Остановился из-за сбоя."}, retry: []string{"f2", "f3", "f4"}, sizes: []int{4},
		},
		{
			name: "nothing added", setup: func(e albumEnv) { e.conv.On("f1", fail(admission.ErrRate)) },
			want: []string{"Не добавил ни одной картинки.", "Не дошла очередь: 4. Сейчас много картинок"}, not: []string{"открой его"}, retry: files(1, 4), sizes: []int{4},
		},
		{
			name: "no clear answer", setup: func(e albumEnv) {
				e.conv.On("f2", func() error { e.sets.Fail("Add", boom); return nil })
			},
			want: []string{"Точно добавил 1 из 4", "Telegram не дал ясного ответа", "Открой пак через /packs", "«Повторить» попробует ещё раз: 2 картинки. Той, про которую нет ответа, там нет."},
			not:  []string{"✅"}, retry: []string{"f3", "f4"}, sizes: []int{3},
		},
		{
			name: "no clear answer about the pack", setup: func(e albumEnv) { e.sets.Fail("Create", boom) },
			want: []string{"не знаю, создался ли для неё пак", "Загляни в /packs"}, not: []string{"Не добавил", "Добавил"}, retry: files(2, 4), sizes: []int{3},
		},
		{
			name: "full in the middle", setup: func(e albumEnv) {
				e.photo("old", "🔥")
				e.sets.Fill(e.repo.Live(userID)[0].Name, stickerbot.MaxPackStickers-3)
			},
			want: []string{"✅ Добавил 4 стикера:\n• «Мои стикеры» — 2\n• «Мои стикеры 2» — 2\nПак «Мои стикеры 2» новый"}, sizes: []int{2, stickerbot.MaxPackStickers},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAlbumEnv(t)
			tt.setup(e)
			e.tap(e.ready(4))
			res := e.api.lastText(t)
			for _, want := range tt.want {
				require.Contains(t, res.form["text"], want)
			}
			for _, not := range tt.not {
				require.NotContains(t, res.form["text"], not)
			}

			for n := range 4 {
				e.conv.On(files(n+1, n+1)[0], nil)
			}
			e.sets.Fail("Add", nil)
			e.sets.Fail("Create", nil)
			before := len(e.conv.Rendered())
			if tt.retry == nil {
				require.NotContains(t, fmt.Sprint(res.data(t)), "st:ar:")
			} else {
				again := res.button(t, "st:ar:")
				e.tap(again)
				e.tap(again)
				require.Contains(t, e.lastToast(), "недоступно", "a retry is used once")
			}
			require.Equal(t, append([]string{}, tt.retry...), append([]string{}, e.conv.Rendered()[before:]...))
			require.Equal(t, tt.sizes, e.sets.Sizes())
		})
	}
}

// The user takes another emoji when Telegram refuses one, for all the images
// that were not added.
func TestAlbumEmojiRefused(t *testing.T) {
	e := newAlbumEnv(t)
	first := e.ready(3)
	e.sets.Fail("Create", stickerbot.ErrBadEmoji)
	e.tap(first)
	ask := e.api.lastText(t)
	require.Contains(t, ask.form["text"], "Telegram не принял этот эмодзи.\n\n3 картинки. Какой эмодзи")
	require.Equal(t, []string{"f1"}, e.conv.Rendered(), "the others would be refused too")

	e.sets.Fail("Create", nil)
	e.text("😎")
	e.timer.fire()
	require.Equal(t, []int{3}, e.sets.Sizes())
	require.Contains(t, e.api.lastText(t).form["text"], "✅ Добавил 3 стикера")
}

func TestAlbumButtons(t *testing.T) {
	e := newAlbumEnv(t)
	emoji := e.ready(3)
	cancel := e.api.lastText(t).button(t, "st:ax:")

	for _, data := range []string{emoji, cancel} {
		e.send(strangerPress(data))
		require.Contains(t, e.lastToast(), "недоступно", "a stranger's tap")
	}
	e.press(emoji)
	e.press(emoji) // a double tap, before the batch even starts
	require.Contains(t, e.lastToast(), "недоступно")
	e.press(cancel)
	require.Contains(t, e.lastToast(), "недоступно")
	e.timer.fire()
	require.Equal(t, files(1, 3), e.conv.Rendered())

	e.album("h", 4, 5)
	e.tap(e.api.lastText(t).button(t, "st:ax:"))
	canceled := e.api.lastText(t)
	require.Equal(t, "Хорошо, стикеры не добавляю.", canceled.form["text"])
	require.Empty(t, canceled.data(t))
	e.text("🔥")
	e.timer.fire()
	require.Len(t, e.conv.Rendered(), 3, "a canceled album takes no emoji")
}

func TestAlbumStop(t *testing.T) {
	e := newAlbumEnv(t)
	emoji := e.ready(4)
	e.conv.On("f2", func() error {
		stop := e.api.all("editMessageText")[0].button(t, "st:as:")
		e.send(strangerPress(stop))
		require.Contains(t, e.lastToast(), "недоступно")
		e.press(stop)
		e.press(stop) // a second tap changes nothing
		require.Contains(t, e.lastToast(), "Останавливаюсь")
		return nil
	})
	e.tap(emoji)
	res := e.api.lastText(t)
	require.Contains(t, res.form["text"], "Добавил 2 из 4")
	require.Contains(t, res.form["text"], "Не дошла очередь: 2. Ты остановил добавление.")
	e.tap(res.button(t, "st:ar:"))
	require.Equal(t, files(1, 4), e.conv.Rendered())
	require.Equal(t, []int{4}, e.sets.Sizes())
}

// Deleting the data leaves neither an album that asks nor one whose parts are
// still coming.
func TestDeleteMyDataForgetsAlbums(t *testing.T) {
	e := newAlbumEnv(t)
	emoji := e.ready(2)
	e.arrive("coming", photoPart(3, "🔥"), photoPart(4, ""))
	e.press("st:wy")
	require.Contains(t, e.api.lastText(t).form["text"], "Удалил твои данные")
	e.tap(emoji)
	require.Contains(t, e.lastToast(), "альбом устарел")
	e.text("🔥")
	require.Contains(t, e.api.lastText(t).form["text"], "Пришли картинку")
	require.Empty(t, e.conv.Rendered())
}

// A user who blocked the bot meanwhile gets no messages, and the bot repeats
// nothing.
func TestAlbumOfBlockedUser(t *testing.T) {
	e := newAlbumEnv(t)
	blocked := answer{code: http.StatusForbidden, desc: "Forbidden: bot was blocked by the user"}
	e.api.script("sendMessage", blocked)
	e.album("g", 1, 2)
	require.Len(t, e.api.all("sendMessage"), 1)

	emoji := e.api.last(t, "sendMessage").button(t, "st:ae:")
	e.api.script("sendMessage", blocked, blocked)
	e.tap(emoji)
	require.Len(t, e.api.all("sendMessage"), 3, "the status and the result, once each")
	require.Equal(t, files(1, 2), e.conv.Rendered())
}

// Two users' albums do not mix, even with the same group id.
func TestAlbumsOfTwoUsers(t *testing.T) {
	e := newAlbumEnv(t)
	e.arrive("g", photoPart(1, ""), photoPart(2, ""))
	other := *photoPart(3, "")
	other.MediaGroupID, other.From, other.Chat = "g", &models.User{ID: 555}, models.Chat{ID: 555, Type: models.ChatTypePrivate}
	e.sendCtx(context.Background(), &models.Update{Message: &other})
	e.timer.fire()
	var texts []string
	for _, c := range e.api.all("sendMessage") {
		texts = append(texts, c.form["chat_id"]+" "+c.form["text"])
	}
	require.ElementsMatch(t, []string{"555 " + askOne, "100 2 картинки. Какой эмодзи у стикеров? Выбери или пришли свой — поставлю его всем."}, texts)
}
