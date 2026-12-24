package telegram_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

// A photo that could not become the next screen goes away, once, when a new
// message stands in for it and not before: until then its buttons are all the
// user has.
func TestLeftPhotoIsDeleted(t *testing.T) {
	mosaic := func(e *env, _ *stickerbottest.Script) call { return e.mosaicOf("ph1") }
	sticker := func(e *env, _ *stickerbottest.Script) call { return e.previewOf("ph1", "🔥") }
	tests := []struct {
		name  string
		photo func(*env, *stickerbottest.Script) call
		// captions and sends are the answers to the edits of the photo's caption
		// and to the new messages after it came.
		captions, sends []answer
		act             func(e *env, conv *stickerbottest.Script, photo call)
		instead         string // the method of the message that stands in for the photo
		shown           string // what the user is left with
	}{
		{
			name: "status of making the mosaic", photo: mosaic, captions: []answer{serverError()},
			act:     func(e *env, _ *stickerbottest.Script, p call) { e.press(p.named(e.t, makeIt)) },
			instead: "sendMessage", shown: "Мозаика 5×4 готова",
		},
		{
			name: "the mosaic is not made", photo: mosaic, captions: []answer{{}, serverError()},
			act: func(e *env, _ *stickerbottest.Script, p call) {
				e.sets.Fail("Create", &stickerbot.RateLimitedError{RetryAfter: time.Minute})
				e.press(p.named(e.t, makeIt))
			},
			instead: "sendMessage", shown: "Telegram просит подождать",
		},
		{
			name: "another grid is not drawn", photo: mosaic, captions: []answer{{}, serverError()},
			act: func(e *env, conv *stickerbottest.Script, p call) {
				conv.Fail("TilesPreview", errors.New("boom"))
				e.press(p.named(e.t, "8×6 · 48"))
			},
			instead: "sendMessage", shown: "Что-то пошло не так",
		},
		{
			name: "emoji typed, its status not sent", photo: mosaic, sends: []answer{serverError()},
			act:     func(e *env, _ *stickerbottest.Script, _ call) { e.text("🔥") },
			instead: "sendPhoto", shown: "Эмодзи: 🔥",
		},
		{
			name: "emoji typed, neither its status nor its preview sent", photo: mosaic, sends: []answer{serverError()},
			act: func(e *env, _ *stickerbottest.Script, _ call) {
				e.api.script("sendPhoto", badPhoto())
				e.text("🔥")
			},
			instead: "sendMessage", shown: "Telegram не принял превью",
		},
		{
			name: "emoji typed, its status not sent, the sticker not made", photo: mosaic, sends: []answer{serverError()},
			act: func(e *env, conv *stickerbottest.Script, _ call) {
				conv.Fail("Sticker", errors.New("boom"))
				e.text("🔥")
			},
			instead: "sendMessage", shown: "Что-то пошло не так",
		},
		{
			name: "back, at the second try", photo: mosaic, sends: []answer{serverError()},
			act: func(e *env, _ *stickerbottest.Script, p call) {
				e.press(p.named(e.t, backIt))
				require.Equal(e.t, p, e.api.lastText(e.t), "still there")
				e.press(p.named(e.t, backIt))
			},
			instead: "sendMessage", shown: "Какой эмодзи",
		},
		{
			name: "another emoji of the sticker", photo: sticker, captions: []answer{serverError()},
			act:     func(e *env, _ *stickerbottest.Script, _ call) { e.text("😎") },
			instead: "sendMessage", shown: "Эмодзи: 😎",
		},
		{
			name: "a text for the sticker typed", photo: sticker,
			act: func(e *env, _ *stickerbottest.Script, _ call) {
				e.choose(styleIt, addTextIt)
				e.text("Мяу")
			},
			instead: "sendMessage", shown: "Добавить этот стикер",
		},
		{
			name: "a text typed, its status not sent", photo: sticker, sends: []answer{serverError()},
			act: func(e *env, _ *stickerbottest.Script, _ call) {
				e.choose(styleIt, addTextIt)
				e.text("Мяу")
			},
			instead: "sendPhoto", shown: "Добавить этот стикер",
		},
		{
			name: "status of adding the sticker", photo: sticker, captions: []answer{serverError()},
			act:     func(e *env, _ *stickerbottest.Script, p call) { e.press(p.named(e.t, addIt)) },
			instead: "sendMessage", shown: "Создал пак",
		},
		{
			name: "the sticker is added", photo: sticker, captions: []answer{{}, serverError()},
			act:     func(e *env, _ *stickerbottest.Script, p call) { e.press(p.named(e.t, addIt)) },
			instead: "sendMessage", shown: "Создал пак",
		},
		{
			name: "the sticker is canceled", photo: sticker, captions: []answer{serverError()},
			act:     func(e *env, _ *stickerbottest.Script, p call) { e.press(p.named(e.t, cancelIt)) },
			instead: "sendMessage", shown: "стикер не добавляю",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, conv := slowRender(t)
			photo := tt.photo(e, conv)
			e.api.script("editMessageCaption", tt.captions...)
			e.api.script("sendMessage", tt.sends...)

			tt.act(e, conv, photo)

			shown := e.api.lastText(t)
			if !shown.assembled() { // the assembled mosaic follows its link
				require.Contains(t, shown.form["text"], tt.shown)
			} else {
				require.Contains(t, e.packShown().form["text"], tt.shown)
			}
			deletes := func(c call) bool { return c.method == "deleteMessage" && c.msg == photo.msg }
			instead := func(c call) bool { return c.method == tt.instead && !c.failed && c.msg > photo.msg }
			require.Greater(t, e.api.index(deletes), e.api.index(instead))
			require.Positive(t, e.api.index(instead))
			times := 0
			for _, c := range e.api.all("deleteMessage") {
				if c.msg == photo.msg {
					times++
				}
			}
			require.Equal(t, 1, times)
		})
	}
}
