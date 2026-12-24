package telegram_test

import (
	"context"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

// The new emoji goes into the caption of the photo. Whatever Telegram says to
// that edit, only the screen with the new emoji adds the sticker.
func TestPreview_captionNotEdited(t *testing.T) {
	notModified := answer{code: 400, desc: "Bad Request: message is not modified"}
	tests := []struct {
		name  string
		ans   answer
		moved bool // to a new text message
	}{
		{"not modified", notModified, false},
		{"photo deleted by the user", messageGone(), true},
		{"flood limit longer than the reply budget", tooManyRequests(30), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, stickerbottest.FakeConverter{W: 800, H: 600, Transparent: true})
			preview := e.previewOf("ph1", "🔥")
			sent := len(e.api.all("sendMessage"))
			e.api.script("editMessageCaption", tt.ans)

			e.text("😎")

			require.Len(t, e.api.all("sendPhoto"), 1)
			e.press(preview.named(t, addIt))
			require.Contains(t, e.lastToast(), "недоступно", "drawn for the old emoji")
			require.Empty(t, e.sets.Calls())
			if !tt.moved {
				require.Len(t, e.api.all("sendMessage"), sent)
				e.press(e.api.last(t, "editMessageCaption").named(t, addIt))
			} else {
				require.Len(t, e.api.all("sendMessage"), sent+1)
				moved := e.api.lastText(t)
				require.Contains(t, moved.form["text"], "Эмодзи: 😎")
				require.NotContains(t, moved.form["text"], "белые", "no picture to speak of")
				require.Equal(t, []string{retryIt, addIt, emojiIt, styleIt, cancelIt}, moved.labels(t))
				e.press(moved.named(t, addIt))
			}
			require.Equal(t, [][]string{{"😎"}}, e.emoji())
		})
	}
}

// The photo is gone when «Add» is pressed, and the add fails: the text that
// stands for it can draw the preview again.
func TestPreview_addFailsAfterThePhotoWasDeleted(t *testing.T) {
	e := defaultEnv(t)
	preview := e.previewOf("ph1", "🔥")
	e.api.script("editMessageCaption", messageGone())
	e.sets.Fail("Upload", errRejected)

	e.press(preview.named(t, addIt))

	failed := e.api.lastText(t)
	require.Equal(t, []string{retryIt, addIt, emojiIt, styleIt, cancelIt}, failed.labels(t))
	e.sets.Fail("Upload", nil)
	e.press(failed.named(t, retryIt))
	require.Len(t, e.api.all("sendPhoto"), 2)
	e.confirm()
	require.Equal(t, [][]string{{"🔥"}}, e.emoji())
}

// The add fails and only then the photo turns out to be gone: the text in its
// place can draw the preview again too.
func TestPreview_photoDeletedWhileAdding(t *testing.T) {
	e := defaultEnv(t)
	preview := e.previewOf("ph1", "🔥")
	upload := e.sets.Block("Upload")
	e.sets.Fail("Upload", errRejected)
	returned := make(chan error, 1)
	go func() {
		e.press(preview.named(t, addIt))
		returned <- nil
	}()
	upload.RequireEntered(t)
	e.api.script("editMessageCaption", messageGone())
	upload.Release()
	require.NoError(t, awaitReturn(t, returned))

	failed := e.api.lastText(t)
	require.Equal(t, "sendMessage", failed.method)
	require.Equal(t, []string{retryIt, addIt, emojiIt, styleIt, cancelIt}, failed.labels(t))
}

// «Add» while the user's one image slot is taken adds nothing and keeps the
// preview's buttons.
func TestPreview_addWhileBusy(t *testing.T) {
	e, script := slowRender(t)
	preview := e.previewOf("ph1", "🔥")
	e.sticker(models.Sticker{FileID: "foreign", Emoji: "🐱", SetName: "someone_else"})
	cp := e.api.last(t, "sendMessage").button(t, "st:cp:")
	gate := script.Block("Sticker")
	returned := make(chan error, 1)
	go func() {
		e.press(cp)
		returned <- nil
	}()
	gate.RequireEntered(t)

	e.press(preview.named(t, addIt))

	busy := e.api.last(t, "editMessageCaption")
	require.Contains(t, busy.form["text"], ownBusy)
	require.Equal(t, preview.labels(t), busy.labels(t))
	require.Empty(t, e.sets.Calls())
	gate.Release()
	require.NoError(t, awaitReturn(t, returned))
	e.press(busy.named(t, addIt))
	require.Equal(t, [][]string{{"🐱"}, {"🔥"}}, e.emoji())
}

// The update expires while its preview is made or sent: nothing is added and
// the user is left with a choice.
func TestPreview_expiredUpdate(t *testing.T) {
	for _, during := range []string{"render", "send"} {
		t.Run(during, func(t *testing.T) {
			e, script := slowRender(t)
			e.photo("ph1", "")
			pick := e.api.lastText(t).button(t, "st:e:")
			render := script.Block("Sticker")
			send := e.api.block("sendPhoto")
			if during == "send" {
				render.Release()
			} else {
				send.Release()
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			returned := make(chan error, 1)
			go func() {
				e.sendCtx(ctx, pressUpdate(pick))
				returned <- nil
			}()
			if during == "send" {
				send.RequireEntered(t)
				cancel()
				send.Release()
			} else {
				render.RequireEntered(t)
				cancel()
			}
			require.NoError(t, awaitReturn(t, returned))

			shown := e.api.lastText(t)
			if during == "send" {
				require.Equal(t, "sendPhoto", shown.method, "a photo on its way is not cut off")
			} else {
				require.Contains(t, shown.form["text"], "Что-то пошло не так")
				render.Release()
				e.press(shown.named(t, retryIt))
			}
			require.Empty(t, e.sets.Calls())
			e.confirm()
			require.Equal(t, [][]string{{"😀"}}, e.emoji())
		})
	}
}

// What the user does after the preview came decides whether its «Add» still
// works.
func TestPreview_leftBehind(t *testing.T) {
	tests := []struct {
		name      string
		meanwhile func(e *env)
		adds      bool
	}{
		{"a new image", func(e *env) { e.photo("ph2", "") }, false},
		{"a file over 20 MB", (*env).sendTooLarge, false},
		{"/newpack", func(e *env) { e.text("/newpack") }, false},
		{"a pack rename", (*env).startRenameOfAnotherPack, false},
		{"deleted data", func(e *env) { e.press("st:wy") }, false},
		{"/feedback", func(e *env) { e.text("/feedback") }, true},
		{"a foreign sticker", func(e *env) {
			e.sticker(models.Sticker{FileID: "foreign", Emoji: "🐱", SetName: "someone_else"})
		}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			add := e.previewOf("ph1", "🔥").named(t, addIt)

			tt.meanwhile(e)
			e.press(add)

			if !tt.adds {
				require.NotEmpty(t, e.lastToast())
				require.Zero(t, e.sets.Count("Upload"))
				return
			}
			require.Equal(t, [][]string{{"🔥"}}, e.emoji())
		})
	}
}

// startRenameOfAnotherPack gives the user one more pack and starts its rename.
func (e *env) startRenameOfAnotherPack() {
	e.t.Helper()
	id := e.seedPacks(stickerbot.KindStickers, 1)[0]
	p, err := e.repo.Pack(e.t.Context(), userID, id)
	require.NoError(e.t, err)
	e.sets.Sets[p.Name] = &stickerbottest.FakeSet{Title: p.Title, Stickers: []stickerbot.SetSticker{{FileID: "f", UniqueID: "u"}}}
	e.press("st:rn:" + string(id) + ":s1")
	require.Contains(e.t, e.api.lastText(e.t).form["text"], "Сейчас пак называется")
}

// sendTooLarge sends an image document over Telegram's download limit.
func (e *env) sendTooLarge() {
	e.send(&models.Update{Message: &models.Message{
		ID: 1, From: &models.User{ID: userTg}, Chat: private(),
		Document: &models.Document{FileID: "doc", MimeType: "image/png", FileSize: 20<<20 + 1},
	}})
}
