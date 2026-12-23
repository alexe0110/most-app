package telegram_test

import (
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

// slowRender is an env whose renders a test can hold.
func slowRender(t *testing.T) (*env, *stickerbottest.Script) {
	conv := fakeConverter(800, 600)
	conv.Script = &stickerbottest.Script{}
	return newEnv(t, conv), conv.Script
}

// A preview is being made when the user does something else. When it is ready,
// it must neither cover the newer screen nor end up on the newer draft.
func TestPreview_lateRender(t *testing.T) {
	tests := []struct {
		name string
		// meanwhile acts during the render; screen has the buttons of the
		// same draft shown before it, the emoji ones included.
		meanwhile func(e *env, screen call)
		photos    int    // previews the user got by the end
		shown     string // what the user is left with
		emoji     string // the emoji of the sticker «Add» then makes; "" if there is nothing to add
	}{
		{"nothing else", func(*env, call) {}, 1, "Эмодзи: 🔥", "🔥"},
		{"another emoji typed", func(e *env, _ call) { e.text("😎") }, 1, "Эмодзи: 😎", "😎"},
		{"another emoji picked", func(e *env, s call) { e.press(s.button(e.t, "st:e:")) }, 1, "Эмодзи: 😀", "😀"},
		{"a second tap on retry", func(e *env, s call) { e.press(s.named(e.t, retryIt)) }, 1, "Эмодзи: 🔥", "🔥"},
		{"cancel", func(e *env, s call) { e.press("st:x:" + tokenOf(e.t, s)) }, 0, "стикер не добавляю", ""},
		{"a new image", func(e *env, _ call) { e.photo("ph2", "") }, 0, "Какой эмодзи", ""},
		{"a new image with an emoji", func(e *env, _ call) { e.photo("ph2", "😎") }, 0, "много картинок в обработке", ""},
		{"a mosaic", func(e *env, s call) { e.press(s.button(e.t, "st:m:")) }, 0, "много картинок в обработке", ""},
		{"back to the emoji", func(e *env, s call) { e.press("st:b:" + tokenOf(e.t, s)) }, 0, "Какой эмодзи", ""},
		{"/newpack", func(e *env, _ call) { e.text("/newpack") }, 0, "Как назвать новый пак", ""},
		{"deleted data", func(e *env, _ call) { e.press("st:wy") }, 0, "Удалил твои данные", ""},
		{"a file over 20 MB", func(e *env, _ call) { e.sendTooLarge() }, 0, "20 МБ", ""},
		{"a pack rename", func(e *env, _ call) { e.startRenameOfAnotherPack() }, 0, "Сейчас пак называется", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, script := slowRender(t)
			script.Fail("Sticker", &stickerbot.RateLimitedError{RetryAfter: 1e9})
			screen := e.previewOf("ph1", "🔥")
			script.Fail("Sticker", nil)
			gate := script.Block("Sticker")
			returned := make(chan error, 1)
			go func() {
				e.press(screen.named(t, retryIt))
				returned <- nil
			}()
			gate.RequireEntered(t)
			require.Contains(t, e.api.lastText(t).form["text"], "Готовлю превью")

			tt.meanwhile(e, screen)
			gate.Release()
			require.NoError(t, stickerbottest.RequireReturn(t, returned))

			require.Contains(t, e.api.lastText(t).form["text"], tt.shown)
			require.Len(t, e.api.all("sendPhoto"), tt.photos)
			require.Len(t, e.api.all("deleteMessage"), 1, "the status does not stay behind")
			require.Equal(t, 2, script.Count("Sticker"), "the failed render and the held one")
			require.Zero(t, e.sets.Count("Upload"), "nothing was added")
			if tt.emoji == "" {
				require.Empty(t, e.api.lastText(t).named(t, addIt))
				return
			}
			e.confirm()
			require.Equal(t, [][]string{{tt.emoji}}, e.emoji())
		})
	}
}

// tokenOf is the draft's token in the emoji buttons of c.
func tokenOf(t *testing.T, c call) string {
	return strings.TrimPrefix(c.button(t, "st:e:"), "st:e:")[:16]
}

// The user may render one picture at a time, so the newer image waits for a
// retry; the old render must not become its preview.
func TestPreview_lateRenderIsNotBoundToANewerImage(t *testing.T) {
	e, script := slowRender(t)
	e.photo("ph1", "")
	pick := e.api.lastText(t).button(t, "st:e:")
	gate := script.Block("Sticker")
	returned := make(chan error, 1)
	go func() {
		e.press(pick)
		returned <- nil
	}()
	gate.RequireEntered(t)
	busy := e.previewOf("ph2", "😎")
	require.Contains(t, busy.form["text"], "много картинок в обработке")

	gate.Release()
	require.NoError(t, stickerbottest.RequireReturn(t, returned))
	require.Empty(t, e.api.all("sendPhoto"))
	require.Equal(t, busy.data(t), e.api.lastText(t).data(t), "the newer screen stays")

	e.press(busy.named(t, retryIt))
	preview := e.api.last(t, "sendPhoto")
	require.Equal(t, "white:png:ph2", preview.photo)
	e.confirm()
	require.Equal(t, [][]string{{"😎"}}, e.emoji())
}

func TestPreview_simultaneousTapsActOnce(t *testing.T) {
	tests := []struct {
		name          string
		first, second string // the buttons pressed at once
		stickers      []int  // each possible number of stickers added
	}{
		{"add twice", addIt, addIt, []int{1}},
		{"add and cancel", addIt, cancelIt, []int{0, 1}},
		{"add and change the emoji", addIt, emojiIt, []int{0, 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			preview := e.previewOf("ph1", "🔥")
			start := make(chan struct{})
			var wg sync.WaitGroup
			for _, name := range []string{tt.first, tt.second} {
				data := preview.named(t, name)
				wg.Go(func() {
					<-start
					e.press(data)
				})
			}
			close(start)
			wg.Wait()

			added := e.sets.Count("Create")
			require.Contains(t, tt.stickers, added)
			require.Len(t, e.repo.Live(userID), added)
			require.Equal(t, added, e.sets.Count("Upload"))
			stale := 0
			for _, c := range e.api.all("answerCallbackQuery") {
				if contains(c, "недоступно") {
					stale++
				}
			}
			require.LessOrEqual(t, stale, 1)
		})
	}
}

// The mosaic is being drawn when the user does something else. The late picture
// must not cover the newer screen, and nothing may be made.
func TestMosaicPreview_lateRender(t *testing.T) {
	tests := []struct {
		name      string
		meanwhile func(e *env, ask call)
		photos    int
		shown     string
	}{
		{"nothing else", func(*env, call) {}, 1, "Сделать мозаику 5×4"},
		{"a second tap", func(e *env, ask call) { e.press(ask.button(e.t, "st:m:")) }, 1, "Сделать мозаику 5×4"},
		{"another grid", func(e *env, ask call) { e.press("st:g:" + tokenOf(e.t, ask) + ":3x2") }, 0, "много картинок в обработке"},
		{"back", func(e *env, ask call) { e.press("st:b:" + tokenOf(e.t, ask)) }, 0, "Какой эмодзи"},
		{"emoji typed", func(e *env, _ call) { e.text("🔥") }, 0, "много картинок в обработке"},
		{"cancel", func(e *env, ask call) { e.press("st:x:" + tokenOf(e.t, ask)) }, 0, "стикер не добавляю"},
		{"a new image", func(e *env, _ call) { e.photo("ph2", "") }, 0, "Какой эмодзи"},
		{"deleted data", func(e *env, _ call) { e.press("st:wy") }, 0, "Удалил твои данные"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, script := slowRender(t)
			e.photo("ph1", "")
			ask := e.api.lastText(t)
			gate := script.Block("TilesPreview")
			returned := make(chan error, 1)
			go func() {
				e.press(ask.button(t, "st:m:"))
				returned <- nil
			}()
			gate.RequireEntered(t)
			require.Contains(t, e.api.lastText(t).form["text"], "Готовлю превью мозаики")

			tt.meanwhile(e, ask)
			gate.Release()
			require.NoError(t, stickerbottest.RequireReturn(t, returned))

			require.Contains(t, e.api.lastText(t).form["text"], tt.shown)
			require.Len(t, e.api.all("sendPhoto"), tt.photos)
			require.Len(t, e.api.all("deleteMessage"), 1, "the status does not stay behind")
			require.Equal(t, 1, script.Count("TilesPreview"), "the user's one render")
			e.requireNothingMade()
		})
	}
}

func TestMosaicPreview_doubleTapMakesOne(t *testing.T) {
	e := defaultEnv(t)
	data := e.mosaicOf("ph1").named(t, makeIt)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			<-start
			e.press(data)
		})
	}
	close(start)
	wg.Wait()

	require.Equal(t, 1, e.sets.Count("Create"))
	require.Len(t, e.repo.Live(userID), 1)
	require.Contains(t, e.packShown().form["text"], "Мозаика 5×4 готова")
}
