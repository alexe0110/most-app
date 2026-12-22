package telegram_test

import (
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"
)

const albumBusy = "Сейчас добавляю твой альбом. Повтори, когда закончу, или останови его."

// The user's other image work gets no turn while an image of their album is
// being added. The bot says why, and the same button works afterwards.
func TestOtherImagesDuringAnAlbum(t *testing.T) {
	tap := func(prepare func(e albumEnv) string) func(albumEnv) func() {
		return func(e albumEnv) func() {
			data := prepare(e)
			return func() { e.press(data) }
		}
	}
	mosaicSizes := func(e albumEnv) call {
		e.photo("alone", "")
		e.press(e.api.lastText(e.t).button(e.t, "st:m:"))
		return e.api.lastText(e.t)
	}
	tests := []struct {
		name string
		// prepare is before the album; what it returns is done during it.
		prepare func(e albumEnv) func()
		again   string // the button of the refusal
		done    string // what it leads to after the album
	}{
		{"a preview", tap(func(e albumEnv) string {
			e.photo("alone", "")
			return e.api.lastText(e.t).button(e.t, "st:e:")
		}), retryIt, "Эмодзи: 😀"},
		{"«Добавить»", tap(func(e albumEnv) string { return e.previewOf("alone", "🔥").named(e.t, addIt) }), addIt, "Добавил в пак"},
		{"a picture with an emoji", func(e albumEnv) func() {
			return func() { e.photo("alone", "🔥") }
		}, retryIt, "Добавил в пак"},
		{"a copy of a sticker", tap(func(e albumEnv) string {
			e.sticker(models.Sticker{FileID: "foreign", Emoji: "🐱", SetName: "someone_else"})
			return e.api.lastText(e.t).button(e.t, "st:cp:")
		}), "➕ В мой пак", "Добавил в пак"},
		{"the sizes of a mosaic", tap(func(e albumEnv) string {
			e.photo("alone", "")
			return e.api.lastText(e.t).button(e.t, "st:m:")
		}), "⬅️ Назад", "Какой эмодзи"},
		{"a mosaic", tap(func(e albumEnv) string { return mosaicSizes(e).button(e.t, "st:g:") }), "⬅️ Назад", "Какой эмодзи"},
		{"a cover", tap(func(e albumEnv) string {
			e.ownPack()
			return e.sendOwn(e.repo.Live(userID)[0]).named(e.t, makeCover)
		}), makeCover, "Поменял обложку"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAlbumEnv(t)
			act := tt.prepare(e)
			var refused call
			e.conv.On("f1", func() error {
				act()
				refused = e.api.lastText(t)
				return nil
			})
			e.tap(e.ready(2))
			require.Contains(t, e.api.lastText(t).form["text"], "✅ Добавил 2 стикера")
			require.Equal(t, albumBusy, refused.form["text"])

			e.press(refused.named(t, tt.again))

			require.Contains(t, e.api.lastText(t).form["text"], tt.done)
		})
	}
}

// A document of an unclear type is not judged without a turn, and not lost: the
// bot asks for the emoji as for a photo.
func TestUnclearDocumentDuringAnAlbum(t *testing.T) {
	e := newAlbumEnv(t)
	var ask call
	e.conv.On("f1", func() error {
		e.send(&models.Update{Message: &models.Message{
			ID: 1, From: &models.User{ID: userTg}, Chat: private(), Document: &models.Document{FileID: "alone"},
		}})
		ask = e.api.lastText(t)
		return nil
	})
	e.tap(e.ready(2))
	require.Equal(t, askOne, ask.form["text"])

	e.press(ask.button(t, "st:e:"))

	require.Len(t, e.api.all("sendPhoto"), 1)
	require.Equal(t, []string{"f1", "f2", "alone"}, e.conv.Rendered())
}
