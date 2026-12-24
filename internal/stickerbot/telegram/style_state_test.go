package telegram_test

import (
	"bytes"
	"errors"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
	"github.com/alexe0110/most-app/internal/stickerbot/telegram"
)

// buttons lists the data of every button the user ever got, each once, in order.
func (e *env) buttons() []string {
	e.api.mu.Lock()
	calls := slices.Clone(e.api.calls)
	e.api.mu.Unlock()
	var all []string
	for _, c := range calls {
		for _, data := range c.data(e.t) {
			if !slices.Contains(all, data) {
				all = append(all, data)
			}
		}
	}
	return all
}

// wipe deletes the user's data.
func (e *env) wipe() {
	e.press("st:wa")
	e.press(e.api.lastText(e.t).button(e.t, "st:wy"))
}

// Whatever ends the picture also ends the question about its text and the render
// under way: nothing of the old look is drawn or shown.
func TestStyle_interrupted(t *testing.T) {
	tests := []struct {
		name string
		do   func(e *env)
	}{
		{"a new picture", func(e *env) { e.photo("ph2", "") }},
		{"the data deleted", func(e *env) { e.wipe() }},
	}
	for _, tt := range tests {
		t.Run(tt.name+" while the bot waits for the text", func(t *testing.T) {
			e := newStyleEnv(t)
			e.previewOf("ph1", "🔥")
			ask := e.choose(styleIt, addTextIt)

			tt.do(e.env)
			e.text("Мяу")
			e.press(ask.named(t, backIt))

			require.Equal(t, []string{"png:ph1"}, e.conv.made)
			require.Empty(t, e.sets.Names())
		})
		t.Run(tt.name+" while the sticker is drawn", func(t *testing.T) {
			e := newStyleEnv(t)
			e.previewOf("ph1", "🔥")
			screen := e.choose(styleIt)
			gate := e.conv.Script.Block("Sticker")
			returned := make(chan error, 1)
			go func() {
				e.press(screen.named(t, thinIt))
				returned <- nil
			}()
			gate.RequireEntered(t)

			tt.do(e.env)
			gate.Release()
			require.NoError(t, awaitReturn(t, returned))

			require.Equal(t, "white:png:ph1", e.api.lastPhoto(), "the old look is not shown")
			e.press(screen.named(t, thinIt))
			require.NotEmpty(t, e.lastToast())
			require.Equal(t, []string{"png:ph1", "png:ph1+thin"}, e.conv.made)
			require.Empty(t, e.sets.Names())
		})
	}
}

func TestStyle_foreignTaps(t *testing.T) {
	e := newStyleEnv(t)
	e.previewOf("ph1", "🔥")
	screen := e.choose(styleIt)
	before := len(e.api.all("editMessageCaption"))

	for _, data := range screen.data(t) {
		e.send(strangerPress(data))
		require.Contains(t, e.lastToast(), "недоступно", data)
	}

	require.Len(t, e.api.all("editMessageCaption"), before)
	require.Equal(t, []string{"png:ph1"}, e.conv.made)
	require.Equal(t, "tinted:png:ph1+thin", func() string { e.choose(thinIt); return e.api.lastPhoto() }())
}

// The look is for one picture: a button made up for a foreign sticker or an
// album does nothing.
func TestStyle_onlyForOnePicture(t *testing.T) {
	tok := func(data string) string { return strings.Split(data, ":")[2] }
	tests := []struct {
		name  string
		token func(e albumEnv) string
	}{
		{"a foreign sticker", func(e albumEnv) string {
			e.sticker(models.Sticker{FileID: "s1", FileUniqueID: "u1", SetName: "other", Emoji: "🔥", Type: "regular"})
			return tok(e.api.lastText(e.t).data(e.t)[0])
		}},
		{"an album", func(e albumEnv) string {
			e.album("g", 1, 2)
			e.timer.fire()
			return tok(e.api.lastText(e.t).button(e.t, "st:ae:"))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAlbumEnv(t)
			token := tt.token(e)
			calls := len(e.api.all("editMessageText")) + len(e.api.all("sendMessage"))

			for _, action := range []string{"o", "b", "t", "1", "r"} {
				e.press("st:s:" + token + ":" + action)
				require.NotEmpty(t, e.lastToast(), action)
			}

			require.Equal(t, calls, len(e.api.all("editMessageText"))+len(e.api.all("sendMessage")))
			require.Empty(t, e.conv.Rendered())
		})
	}
}

// A user who blocked the bot gets nothing more, and the picture is given up.
func TestStyle_blockedBot(t *testing.T) {
	blocked := answer{code: http.StatusForbidden, desc: "Forbidden: bot was blocked by the user"}
	e := newStyleEnv(t)
	e.previewOf("ph1", "🔥")
	screen := e.choose(styleIt)
	sent := len(e.api.all("sendPhoto")) + len(e.api.all("sendMessage"))
	e.api.script("editMessageCaption", blocked)
	e.api.script("editMessageMedia", blocked)

	e.press(screen.named(t, thinIt))

	require.Equal(t, sent, len(e.api.all("sendPhoto"))+len(e.api.all("sendMessage")))
	for _, data := range screen.data(t) {
		e.press(data)
		require.Contains(t, e.lastToast(), "недоступно", data)
	}
	require.Empty(t, e.sets.Names())
}

// A second tap asks for the same screen: Telegram's refusal to change nothing
// does not send another message.
func TestStyle_notModified(t *testing.T) {
	same := answer{code: http.StatusBadRequest, desc: "Bad Request: message is not modified"}
	e := newStyleEnv(t)
	first := e.previewOf("ph1", "🔥")
	screen := e.choose(styleIt)
	ask := e.choose(addTextIt)
	sent := len(e.api.all("sendPhoto")) + len(e.api.all("sendMessage"))
	e.api.script("editMessageCaption", same, same, same)

	e.press(screen.named(t, addTextIt))
	e.press(ask.named(t, backIt))
	e.press(first.named(t, styleIt))

	require.Equal(t, sent, len(e.api.all("sendPhoto"))+len(e.api.all("sendMessage")))
	e.press(screen.named(t, backIt))
	e.confirm()
	require.Equal(t, "png:ph1", e.conv.made[len(e.conv.made)-1])
}

func TestStyle_commandsWhileWaitingForText(t *testing.T) {
	t.Run("a text starting with a slash is a command", func(t *testing.T) {
		e := newStyleEnv(t)
		e.previewOf("ph1", "🔥")
		e.choose(styleIt, addTextIt)

		e.text("/мяу")

		require.Contains(t, e.api.lastText(t).form["text"], "Что я умею")
		require.Equal(t, []string{"png:ph1"}, e.conv.made)
		e.text("Мяу")
		require.Equal(t, "white:png:ph1+«Мяу»", e.api.lastPhoto())
	})
	t.Run("a message to the team is not drawn", func(t *testing.T) {
		e := newStyleEnv(t)
		e.previewOf("ph1", "🔥")
		e.choose(styleIt, addTextIt)
		e.text("/feedback")

		e.text("Не работает")

		require.NotEmpty(t, e.sentTo(supportChat))
		require.Equal(t, []string{"png:ph1"}, e.conv.made)
		e.text("Мяу")
		require.Equal(t, "white:png:ph1+«Мяу»", e.api.lastPhoto())
	})
	t.Run("asking for the text leaves the support mode", func(t *testing.T) {
		e := newStyleEnv(t)
		e.previewOf("ph1", "🔥")
		screen := e.choose(styleIt)
		e.text("/feedback")
		e.press(screen.named(t, addTextIt))

		e.text("Мяу")

		require.Empty(t, e.sentTo(supportChat))
		require.Equal(t, "white:png:ph1+«Мяу»", e.api.lastPhoto())
	})
}

// A title the bot asks for takes the place of the text for the sticker: what is
// typed next names the pack and is not drawn.
func TestStyle_titleAskedInstead(t *testing.T) {
	tests := []struct {
		name  string
		ask   func(e *env, card call)
		shown string
		title func(e *env) string // the title typed, where it belongs
	}{
		{"/newpack", func(e *env, _ call) { e.text("/newpack") }, "Следующий стикер начнёт пак «Псы", func(e *env) string {
			return e.repo.SettingsByUser[userID].NextTitle
		}},
		{"a rename", func(e *env, card call) { e.startRename(card) }, "Пак будет называться «Псы" + suffix, func(e *env) string {
			e.choose("Сохранить")
			return strings.TrimSuffix(e.repo.Live(userID)[0].Title, suffix)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newStyleEnv(t)
			card := e.ownPack()
			e.previewOf("ph1", "🔥")
			screen := e.choose(styleIt)
			ask := e.choose(addTextIt)
			drawn := len(e.conv.made)

			tt.ask(e.env, card)
			e.text("Псы")

			require.Contains(t, e.api.lastText(t).form["text"], tt.shown)
			require.Equal(t, "Псы", tt.title(e.env))
			for _, data := range append(screen.data(t), ask.data(t)...) {
				e.press(data)
				require.Contains(t, e.lastToast(), "недоступно", data)
			}
			e.text("Мяу")
			require.Contains(t, e.api.lastText(t).form["text"], "Пришли картинку", "the picture is given up")
			require.Len(t, e.conv.made, drawn)
		})
	}
}

// Telegram refuses a title while the bot waits for the text of a newer picture:
// it does not ask for another title, and the text goes to the sticker.
func TestStyle_titleRefusedMeanwhile(t *testing.T) {
	e := newStyleEnv(t)
	save := e.previewed(e.ownPack(), "Псы").named(t, "Сохранить")
	e.previewOf("ph1", "🔥")
	e.choose(styleIt, addTextIt)
	e.sets.Fail("SetTitle", stickerbot.ErrRejected)

	e.press(save)
	require.Equal(t, "Telegram не принял это название, оно осталось прежним.", e.api.lastText(t).form["text"])
	e.text("Мяу")

	require.Equal(t, "white:png:ph1+«Мяу»", e.api.lastPhoto())
	require.Equal(t, "Коты"+suffix, e.repo.Live(userID)[0].Title)
	require.Empty(t, e.repo.SettingsByUser[userID].NextTitle)
	require.Equal(t, 1, e.sets.Count("SetTitle"))
}

// The text on a sticker is the user's own words: no outcome of it is logged with
// them.
func TestStyle_textIsNotLogged(t *testing.T) {
	const marker = "Секрет"
	var logs bytes.Buffer
	conv := &lookConverter{FakeConverter: stickerbottest.FakeConverter{W: 800, H: 600, Script: &stickerbottest.Script{}}}
	e := styleEnv{newEnvWith(t, conv, func(d *telegram.Deps) {
		d.Log = slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}), conv}
	e.previewOf("ph1", "🔥")
	e.choose(styleIt, addTextIt)

	e.text(marker + strings.Repeat("я", stickerbot.MaxStickerText))
	e.text(marker + " Қ")
	e.conv.Script.Fail("Sticker", stickerbot.ErrTextDoesNotFit)
	e.text(marker)
	e.conv.Script.Fail("Sticker", errors.New("render failed"))
	e.text(marker)
	e.conv.Script.Fail("Sticker", nil)
	e.press(e.api.lastText(t).button(t, "st:e:"))
	e.choose(styleIt, newTextIt)
	e.api.script("editMessageCaption", serverError())
	e.api.script("sendPhoto", serverError(), serverError())
	e.api.script("sendMessage", serverError())
	e.text(marker)

	require.Contains(t, logs.String(), "preview sticker", "the failures are logged")
	require.NotContains(t, logs.String(), marker)
	require.NotContains(t, logs.String(), "Қ")
}

// Taps that come together leave one choice, and «Add» still puts in the pack
// what the last preview drew.
func TestStyle_concurrentTaps(t *testing.T) {
	for range 5 {
		e := newStyleEnv(t)
		e.previewOf("ph1", "🔥")
		screen := e.choose(styleIt)
		var wg sync.WaitGroup
		for _, data := range append(screen.data(t), screen.data(t)...) {
			wg.Add(1)
			go func() {
				defer wg.Done()
				e.press(data)
			}()
		}
		wg.Wait()

		if back := e.api.lastText(t).named(t, backIt); back != "" { // a question or the choices
			e.press(back)
		}
		if back := e.api.lastText(t).named(t, backIt); back != "" {
			e.press(back)
		}
		shown := e.api.lastPhoto()
		e.confirm()
		require.Equal(t, stickerOf(shown), e.conv.made[len(e.conv.made)-1])
		require.Equal(t, []int{1}, e.sets.Sizes())
	}
}

// Whatever is tapped, typed or fails, in whatever order, and however old the
// button: the pack gets what the last preview the user saw drew.
func TestStyle_anyOrderAddsWhatWasShown(t *testing.T) {
	const walks, steps = 60, 25
	typed := []string{"Мяу", "Гав", "😎", "🔥", "Қ", strings.Repeat("я", stickerbot.MaxStickerText+1)}
	failures := []error{stickerbot.ErrTextDoesNotFit, &stickerbot.RateLimitedError{RetryAfter: 1e9}}
	added := 0
	for seed := range walks {
		e := newStyleEnv(t)
		rng := rand.New(rand.NewPCG(uint64(seed), 1))
		e.previewOf("ph1", "🔥")
		shown := e.api.lastPhoto()
		var path []string
		press := func(from []string) {
			from = slices.DeleteFunc(slices.Clone(from), func(d string) bool {
				return strings.HasPrefix(d, "st:x:") || strings.HasPrefix(d, "st:mm:")
			})
			if len(from) > 0 {
				data := from[rng.IntN(len(from))]
				parts := strings.Split(data, ":")
				path = append(path, parts[1]+":"+strings.Join(parts[3:], ":"))
				e.press(data)
			}
		}
		for range steps {
			switch n := rng.IntN(20); {
			case n < 11:
				press(e.api.lastText(t).data(t))
			case n < 14:
				press(e.buttons())
			case n < 17:
				text := typed[rng.IntN(len(typed))]
				path = append(path, "text "+text)
				e.text(text)
			case n < 18: // a call Telegram refuses; the next one of its kind passes
				method := []string{"editMessageMedia", "editMessageCaption"}[rng.IntN(2)]
				path = append(path, "refused: "+method)
				e.api.script(method, []answer{badPhoto(), messageGone(), serverError()}[rng.IntN(3)])
				press(e.api.lastText(t).data(t))
			default:
				err := failures[rng.IntN(len(failures))]
				path = append(path, "failing: "+err.Error())
				e.conv.Script.Fail("Sticker", err)
				press(e.api.lastText(t).data(t))
				e.conv.Script.Fail("Sticker", nil)
			}
			if photo := e.api.lastPhoto(); !strings.HasPrefix(photo, "mosaic:") {
				shown = photo
			}
			if e.sets.Count("Upload") > 0 {
				require.Equal(t, stickerOf(shown), e.conv.made[len(e.conv.made)-1], "walk %d: %q", seed, path)
				added++
				break
			}
		}
	}
	require.Greater(t, added, walks/4, "the walks hardly ever add")
}
