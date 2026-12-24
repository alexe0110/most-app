package telegram_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

const (
	addIt    = "➕ Добавить"
	emojiIt  = "✏️ Изменить эмодзи"
	styleIt  = "🎨 Оформить"
	cancelIt = "Отмена"
	retryIt  = "Повторить"
)

// labels lists the texts of the call's buttons, row by row.
func (c call) labels(t *testing.T) []string {
	var out []string
	for _, row := range c.markup(t).InlineKeyboard {
		for _, b := range row {
			out = append(out, b.Text)
		}
	}
	return out
}

// confirm adds the sticker of the preview on the screen.
func (e *env) confirm() {
	e.t.Helper()
	add := e.api.lastText(e.t).named(e.t, addIt)
	require.NotEmpty(e.t, add, "no preview")
	e.press(add)
}

// previewOf sends a photo and types an emoji; it returns the preview.
func (e *env) previewOf(fileID, emoji string) call {
	e.t.Helper()
	e.photo(fileID, "")
	e.text(emoji)
	return e.api.lastText(e.t)
}

// emoji lists the emoji of the user's only pack, sticker by sticker.
func (e *env) emoji() [][]string {
	e.t.Helper()
	require.Len(e.t, e.sets.Names(), 1)
	return e.sets.Set(e.sets.Names()[0]).Emoji
}

func badPhoto() answer {
	return answer{code: http.StatusBadRequest, desc: "Bad Request: PHOTO_INVALID_DIMENSIONS"}
}

func TestPreview(t *testing.T) {
	e := defaultEnv(t)
	e.photo("ph1", "")
	e.press(e.api.lastText(t).button(t, "st:e:"))

	require.Contains(t, e.api.last(t, "editMessageText").form["text"], "Готовлю превью")
	require.Empty(t, e.api.last(t, "editMessageText").data(t))
	require.Len(t, e.api.all("deleteMessage"), 1, "the status goes away")
	preview := e.api.last(t, "sendPhoto")
	require.Equal(t, "white:png:ph1", preview.photo)
	require.Equal(t, "Добавить этот стикер в пак?\nЭмодзи: 😀", preview.form["text"])
	require.Equal(t, []string{addIt, emojiIt, styleIt, cancelIt}, preview.labels(t))
	require.Equal(t, []string(nil), e.sets.Calls(), "a preview does not touch Telegram's sets")
	require.Empty(t, e.repo.Live(userID))

	e.press(preview.named(t, addIt))
	require.Contains(t, e.api.lastText(t).form["text"], "Создал пак")
	require.Equal(t, "editMessageCaption", e.api.lastText(t).method)
	for _, data := range preview.data(t) {
		e.press(data)
		require.Contains(t, e.lastToast(), "недоступно", data)
	}
	require.Equal(t, []string{"Upload", "Create", "Get"}, e.sets.Calls())
	require.Equal(t, [][]string{{"😀"}}, e.emoji())
	require.Len(t, e.api.all("sendPhoto"), 1)
	require.Len(t, e.api.all("sendMessage"), 1, "only the emoji question")
}

func TestPreview_transparencyIsNamed(t *testing.T) {
	for _, transparent := range []bool{false, true} {
		conv := fakeConverter(800, 600)
		conv.Transparent = transparent
		e := newEnv(t, conv)
		const note = "Прозрачные места здесь белые"
		require.Equal(t, transparent, contains(e.previewOf("ph1", "🔥"), note))
		e.text("😎")
		require.Equal(t, transparent, contains(e.api.last(t, "editMessageCaption"), note), "kept with another emoji")
	}
}

func TestPreview_cancel(t *testing.T) {
	e := defaultEnv(t)
	preview := e.previewOf("ph1", "🔥")
	e.press(preview.named(t, cancelIt))
	shown := e.api.lastText(t)
	require.Equal(t, "Хорошо, стикер не добавляю.", shown.form["text"])
	require.Empty(t, shown.data(t))
	for _, data := range preview.data(t) {
		e.press(data)
		require.Contains(t, e.lastToast(), "недоступно", data)
	}
	e.text("😎")
	require.Contains(t, e.api.lastText(t).form["text"], "Пришли картинку")
	require.Empty(t, e.sets.Calls())
}

func TestPreview_changeEmoji(t *testing.T) {
	e := defaultEnv(t)
	preview := e.previewOf("ph1", "🔥")
	e.press(preview.named(t, emojiIt))
	ask := e.api.lastText(t)
	require.Equal(t, "editMessageCaption", ask.method)
	require.Contains(t, ask.form["text"], "Какой эмодзи")
	e.press(preview.named(t, addIt))
	require.Contains(t, e.lastToast(), "недоступно", "the choice is open again")

	e.press(ask.button(t, "st:e:"))
	require.Contains(t, e.api.lastText(t).form["text"], "Эмодзи: 😀")
	e.text("😎 👍")
	changed := e.api.lastText(t)
	require.Contains(t, changed.form["text"], "Эмодзи: 😎 👍")
	require.Equal(t, "editMessageCaption", changed.method)
	require.Len(t, e.api.all("sendPhoto"), 1, "the picture is not rendered again")
	require.Empty(t, e.sets.Calls())

	e.press(changed.named(t, addIt))
	require.Equal(t, [][]string{{"😎", "👍"}}, e.emoji())
}

// The caption could not be edited, so the photo still names the old emoji: its
// button must not add another one.
func TestPreview_photoWithTheOldEmojiAddsNothing(t *testing.T) {
	e := defaultEnv(t)
	preview := e.previewOf("ph1", "🔥")
	e.api.script("editMessageCaption", serverError())
	e.text("😎")
	moved := e.api.lastText(t)
	require.Equal(t, "sendMessage", moved.method)

	e.press(preview.named(t, addIt))
	require.Contains(t, e.lastToast(), "недоступно")
	require.Empty(t, e.sets.Calls())
	e.press(moved.named(t, addIt))
	require.Equal(t, [][]string{{"😎"}}, e.emoji())
	require.Equal(t, "editMessageText", e.api.lastText(t).method, "the draft moved to the text")
}

func TestPreview_mosaicFromThePhoto(t *testing.T) {
	e := defaultEnv(t)
	e.press(e.previewOf("ph1", "🔥").named(t, emojiIt))
	sends := len(e.api.all("sendMessage"))
	e.press(e.api.lastText(t).button(t, "st:m:"))
	mosaic := e.api.lastText(t)
	require.Equal(t, "editMessageMedia", mosaic.method, "it takes the place of the sticker")
	require.Equal(t, "mosaic:5x4:ph1", mosaic.photo)
	e.press(mosaic.button(t, "st:b:"))
	ask := e.api.lastText(t)
	require.Contains(t, ask.form["text"], "Какой эмодзи")
	require.Equal(t, "sendMessage", ask.method, "not under the picture of the mosaic")
	e.press(ask.button(t, "st:m:"))
	e.press(e.api.lastText(t).named(t, makeIt))

	require.Contains(t, e.packShown().form["text"], "готова")
	require.Len(t, e.api.all("sendMessage"), sends+2, "the question and the mosaic itself")
	require.Equal(t, stickerbot.KindMosaic, e.repo.Live(userID)[0].Kind)
}

func TestPreview_renderFails(t *testing.T) {
	tests := []struct {
		name  string
		err   error
		want  string
		retry bool
	}{
		{"busy", admission.ErrBusy, "много картинок в обработке", true},
		{"unknown failure", errors.New("boom"), "Что-то пошло не так", true},
		{"unreadable", stickerbot.ErrUnsupportedImage, "Не смог прочитать картинку", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conv := fakeConverter(800, 600)
			conv.Script = &stickerbottest.Script{}
			conv.Script.Fail("Sticker", tt.err)
			e := newEnv(t, conv)

			failed := e.previewOf("ph1", "🔥")

			require.Contains(t, failed.form["text"], tt.want)
			require.Empty(t, e.api.all("sendPhoto"))
			require.Empty(t, e.sets.Calls())
			if !tt.retry {
				require.Empty(t, failed.data(t))
				e.text("😎")
				require.Contains(t, e.api.lastText(t).form["text"], "Пришли картинку")
				return
			}
			require.NotEmpty(t, failed.button(t, "st:e:"), "the emoji buttons come back")
			conv.Script.Fail("Sticker", nil)
			e.press(failed.named(t, retryIt))
			require.Contains(t, e.api.last(t, "sendPhoto").form["text"], "Эмодзи: 🔥")
			e.confirm()
			require.Equal(t, [][]string{{"🔥"}}, e.emoji())
		})
	}
}

func TestPreview_photoNotSent(t *testing.T) {
	const refused, unsure = "Telegram не принял превью", "не знаю, дошло ли превью"
	tests := []struct {
		name string
		ans  answer
		want string
	}{
		{"extreme proportions", badPhoto(), refused},
		{"flood limit", tooManyRequests(30), refused},
		{"telegram is down", serverError(), unsure},
		{"answer lost", lostAnswer(), unsure},
		{"connection broken", answer{drop: true}, unsure},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			e.api.script("sendPhoto", tt.ans, tt.ans)

			failed := e.previewOf("ph1", "🔥")

			require.Contains(t, failed.form["text"], tt.want)
			require.Contains(t, failed.form["text"], "Эмодзи: 🔥")
			require.Equal(t, []string{retryIt, addIt, emojiIt, styleIt, cancelIt}, failed.labels(t))
			require.Empty(t, e.sets.Calls(), "nothing was added")
			e.press(failed.named(t, retryIt))
			again := e.api.lastText(t)
			require.Contains(t, again.form["text"], tt.want)
			require.Len(t, e.api.all("sendPhoto"), 2, "never repeated by itself")

			e.press(failed.named(t, addIt))
			require.Contains(t, e.lastToast(), "недоступно", "an older screen")
			e.press(again.named(t, addIt))
			require.Contains(t, e.api.lastText(t).form["text"], "Создал пак")
			require.Equal(t, [][]string{{"🔥"}}, e.emoji())
		})
	}
}

func TestPreview_blockedBot(t *testing.T) {
	e := defaultEnv(t)
	e.api.script("sendPhoto", answer{code: http.StatusForbidden, desc: "Forbidden: bot was blocked by the user"})
	e.photo("ph1", "")
	e.text("🔥")
	require.Len(t, e.api.all("sendMessage"), 2, "the question and the status, nothing after the refusal")
	require.Empty(t, e.api.all("editMessageText"))
	require.Empty(t, e.sets.Calls())
}

// The photo arrived but its answer was lost: the user sees it and the text. Both
// lead to the same draft, which is added once.
func TestPreview_lostPhotoActsOnTheSameDraft(t *testing.T) {
	e := defaultEnv(t)
	e.api.script("sendPhoto", lostAnswer())
	text := e.previewOf("ph1", "🔥")
	photo := e.api.last(t, "sendPhoto")
	require.False(t, photo.failed)

	e.press(photo.named(t, addIt))
	require.Contains(t, e.api.lastText(t).form["text"], "Создал пак")
	e.press(text.named(t, addIt))
	require.Contains(t, e.lastToast(), "недоступно")
	require.Equal(t, 1, e.sets.Count("Create"))
}

func TestPreview_statusNotDeleted(t *testing.T) {
	e := defaultEnv(t)
	e.api.script("deleteMessage", serverError())
	e.previewOf("ph1", "🔥")
	require.Empty(t, e.api.last(t, "sendMessage").data(t), "the status has no buttons to press")
	e.confirm()
	require.Equal(t, [][]string{{"🔥"}}, e.emoji())
}

func TestPreview_unconfirmedAddOffersNoRetry(t *testing.T) {
	e := defaultEnv(t)
	e.photo("before", "🙂")
	preview := e.previewOf("ph1", "🔥")
	e.sets.Lose("Add", context.DeadlineExceeded)
	e.sets.Fail("Get", errors.New("telegram is down"))
	e.press(preview.named(t, addIt))
	shown := e.api.lastText(t)
	require.Contains(t, shown.form["text"], "не знаю, добавился ли стикер")
	require.Empty(t, shown.data(t))
	e.press(preview.named(t, addIt))
	require.Contains(t, e.lastToast(), "недоступно")
	require.Equal(t, 1, e.sets.Count("Add"))
}

func contains(c call, text string) bool { return strings.Contains(c.form["text"], text) }
