package telegram_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

const (
	noOutlineIt = "Без обводки"
	thinIt      = "Тонкая обводка"
	thickIt     = "Толстая обводка"
	addTextIt   = "Добавить текст"
	newTextIt   = "Сменить текст"
	noTextIt    = "Убрать текст"
	contourIt   = "Текст с контуром"
	plateIt     = "Текст на плашке"
	resetIt     = "Сбросить оформление"
)

// styleEnv is an env that remembers the stickers it drew and whose renders a
// test can hold or fail.
type styleEnv struct {
	*env
	conv *lookConverter
}

// lookConverter draws pictures that have an edge for an outline, unless solid.
// A decorated sticker has none left.
type lookConverter struct {
	stickerbottest.FakeConverter
	solid bool
	made  []string // read it only while no handler runs
}

func (c *lookConverter) Sticker(ctx context.Context, data []byte, style stickerbot.Style) ([]byte, error) {
	out, err := c.FakeConverter.Sticker(ctx, data, style)
	if err == nil {
		c.made = append(c.made, string(out))
	}
	return out, err
}

func (c *lookConverter) Flatten(ctx context.Context, sticker []byte, style stickerbot.Style) (stickerbot.Preview, error) {
	p, err := c.FakeConverter.Flatten(ctx, sticker, style)
	p.Transparent, p.CutOut = !c.solid, !c.solid && style == stickerbot.Style{}
	return p, err
}

func newStyleEnv(t *testing.T) styleEnv {
	conv := &lookConverter{FakeConverter: stickerbottest.FakeConverter{W: 800, H: 600, Script: &stickerbottest.Script{}}}
	return styleEnv{newEnv(t, conv), conv}
}

// choose taps the buttons with these labels, each on the screen the last one led
// to, and returns the screen they end on.
func (e *env) choose(labels ...string) call {
	e.t.Helper()
	for _, label := range labels {
		data := e.api.lastText(e.t).named(e.t, label)
		require.NotEmpty(e.t, data, "no %q in %v", label, e.api.lastText(e.t).labels(e.t))
		e.press(data)
	}
	return e.api.lastText(e.t)
}

// lastPhoto is the newest photo the user got.
func (a *api) lastPhoto() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, c := range slices.Backward(a.calls) {
		if c.photo != "" && !c.failed {
			return c.photo
		}
	}
	return ""
}

// stickerOf is the sticker in a preview, which names its background first.
func stickerOf(photo string) string {
	_, sticker, _ := strings.Cut(photo, ":")
	return sticker
}

// Every choice draws the sticker again, and «Add» puts that very one in the pack.
func TestStyle_choices(t *testing.T) {
	write := func(text string) func(*env) {
		return func(e *env) {
			ask := addTextIt
			if e.api.lastText(e.t).named(e.t, ask) == "" {
				ask = newTextIt
			}
			require.Contains(e.t, e.choose(ask).form["text"], "до 40\u00a0символов")
			e.text(text)
		}
	}
	tap := func(label string) func(*env) { return func(e *env) { e.choose(label) } }
	tests := []struct {
		name    string
		choices []func(*env) // one on each visit of the style screen
		photo   string
		offers  []string // the style screen after them
	}{
		{"nothing", nil, "white:png:ph1", []string{thinIt, thickIt, addTextIt, backIt}},
		{"thin outline", []func(*env){tap(thinIt)}, "tinted:png:ph1+thin", []string{noOutlineIt, thickIt, addTextIt, resetIt, backIt}},
		{"another outline", []func(*env){tap(thinIt), tap(thickIt)}, "tinted:png:ph1+thick", []string{noOutlineIt, thinIt, addTextIt, resetIt, backIt}},
		{"no outline again", []func(*env){tap(thickIt), tap(noOutlineIt)}, "white:png:ph1", []string{thinIt, thickIt, addTextIt, backIt}},
		{"text", []func(*env){write(" Ну\nвсё ")}, "white:png:ph1+«Ну всё»", []string{thinIt, thickIt, newTextIt, noTextIt, plateIt, resetIt, backIt}},
		{"text on a plate", []func(*env){write("Мяу"), tap(plateIt)}, "tinted:png:ph1+«Мяу»+plate", []string{thinIt, thickIt, newTextIt, noTextIt, contourIt, resetIt, backIt}},
		{"contour again", []func(*env){write("Мяу"), tap(plateIt), tap(contourIt)}, "white:png:ph1+«Мяу»", []string{thinIt, thickIt, newTextIt, noTextIt, plateIt, resetIt, backIt}},
		{"another text", []func(*env){write("Мяу"), tap(plateIt), write("Гав")}, "tinted:png:ph1+«Гав»+plate", []string{thinIt, thickIt, newTextIt, noTextIt, contourIt, resetIt, backIt}},
		{"no text again", []func(*env){write("Мяу"), tap(plateIt), tap(noTextIt)}, "white:png:ph1", []string{thinIt, thickIt, addTextIt, backIt}},
		{"markup is just text", []func(*env){write("<b>&amp;</b>")}, "white:png:ph1+«<b>&amp;</b>»", []string{thinIt, thickIt, newTextIt, noTextIt, plateIt, resetIt, backIt}},
		{"outline and text", []func(*env){tap(thinIt), write("Мяу")}, "tinted:png:ph1+thin+«Мяу»", []string{noOutlineIt, thickIt, newTextIt, noTextIt, plateIt, resetIt, backIt}},
		{"reset", []func(*env){tap(thinIt), write("Мяу"), tap(plateIt), tap(resetIt)}, "white:png:ph1", []string{thinIt, thickIt, addTextIt, backIt}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newStyleEnv(t)
			shown := e.previewOf("ph1", "🔥")
			for _, choice := range tt.choices {
				e.choose(styleIt)
				choice(e.env)
				shown = e.api.lastText(t)
			}
			require.Equal(t, tt.photo, shown.photo)
			require.Equal(t, []string{addIt, emojiIt, styleIt, cancelIt}, shown.labels(t))
			tinted := strings.HasPrefix(tt.photo, "tinted:")
			require.Equal(t, tinted, contains(shown, "Прозрачные места здесь серо-голубые"))
			require.Equal(t, !tinted, contains(shown, "Прозрачные места здесь белые"))

			screen := e.choose(styleIt)
			require.Equal(t, "Как оформить стикер?\nЭмодзи: 🔥", screen.form["text"])
			require.Equal(t, tt.offers, screen.labels(t))
			drawn := len(e.conv.made)
			e.choose(backIt)
			require.Len(t, e.conv.made, drawn, "the photo is on the screen already")

			e.confirm()
			require.Len(t, e.conv.made, drawn+1)
			require.Equal(t, stickerOf(tt.photo), e.conv.made[drawn])
			require.Equal(t, [][]string{{"🔥"}}, e.emoji())
		})
	}
}

// Without an edge an outline would be a frame, so the bot tells how to get one.
func TestStyle_noOutlineForASolidPicture(t *testing.T) {
	e := newStyleEnv(t)
	e.conv.solid = true
	e.previewOf("ph1", "🔥")
	for range 2 { // without a text and with one
		screen := e.choose(styleIt)
		require.Contains(t, screen.form["text"], "«📎 → Файл»")
		require.Empty(t, screen.named(t, thinIt))
		require.Empty(t, screen.named(t, thickIt))
		e.choose(screen.labels(t)[0])
		e.text("Мяу")
		require.NotContains(t, e.api.lastText(t).form["text"], "Прозрачные места")
	}
	require.NotContains(t, e.choose(styleIt, plateIt).form["text"], "Прозрачные места")
}

func TestStyle_badText(t *testing.T) {
	tests := []struct{ name, typed, answer string }{
		{"too long", strings.Repeat("я", stickerbot.MaxStickerText+1), "Текст слишком длинный: можно до 40\u00a0символов."},
		{"a whole message", strings.Repeat("я", 4096), "Текст слишком длинный"},
		{"control characters", "\x07\x1b", "скрытые символы или знаки над буквами"},
		{"kazakh", "Сәлем, қалай?", "Этих символов нет в моём шрифте: ә, қ."},
		{"emoji only", "🔥", "Этих символов нет в моём шрифте: 🔥."},
		{"emoji with a selector", "Люблю ❤️", "Этих символов нет в моём шрифте: ❤."},
		{"an accent", "за\u0301мок", "скрытые символы или знаки над буквами"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newStyleEnv(t)
			e.previewOf("ph1", "🔥")
			ask := e.choose(styleIt, thinIt, styleIt, addTextIt)

			e.text(tt.typed)

			require.Contains(t, e.api.lastText(t).form["text"], tt.answer)
			require.Len(t, e.conv.made, 2, "nothing is drawn")
			e.text("Мяу")
			require.Equal(t, "tinted:png:ph1+thin+«Мяу»", e.api.lastText(t).photo, "the bot still waits for a text")
			e.press(ask.named(t, backIt))
			require.Equal(t, "Как оформить стикер?\nЭмодзи: 🔥", e.api.lastText(t).form["text"])
		})
	}
}

// Only the render knows that a text has no room. The look goes back to that of
// the last preview, and the bot waits for another text.
func TestStyle_textDoesNotFit(t *testing.T) {
	tests := []struct {
		name  string
		try   func(e *env) // makes the text too large
		photo string       // the preview left on the screen, "" if it is above the user's message
		old   string       // the look to go back to
	}{
		{"typed", func(e *env) { e.choose(styleIt, newTextIt); e.text("Длинное слово") }, "", "tinted:png:ph1+thin+«Мяу»"},
		{"on a plate", func(e *env) { e.choose(styleIt, plateIt) }, "tinted:png:ph1+thin+«Мяу»", "tinted:png:ph1+thin+«Мяу»"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newStyleEnv(t)
			e.previewOf("ph1", "🔥")
			e.choose(styleIt, thinIt, styleIt, addTextIt)
			e.text("Мяу")
			drawn := len(e.conv.made)
			e.conv.Script.Fail("Sticker", stickerbot.ErrTextDoesNotFit)
			tt.try(e.env)
			e.conv.Script.Fail("Sticker", nil)

			failed := e.api.lastText(t)
			require.Contains(t, failed.form["text"], "Текст не помещается на стикер")
			require.Equal(t, []string{backIt}, failed.labels(t))
			back := e.choose(backIt, backIt)
			if tt.photo == "" {
				require.Equal(t, tt.old, back.photo)
			} else {
				require.Len(t, e.conv.made, drawn, "still on the screen")
			}

			e.choose(styleIt, newTextIt)
			e.text("Гав")
			require.Equal(t, "tinted:png:ph1+thin+«Гав»", e.api.lastText(t).photo)
		})
	}
	t.Run("another text at once", func(t *testing.T) {
		e := newStyleEnv(t)
		e.previewOf("ph1", "🔥")
		e.choose(styleIt, addTextIt)
		e.conv.Script.Fail("Sticker", stickerbot.ErrTextDoesNotFit)
		e.text("Длинное слово")
		e.conv.Script.Fail("Sticker", nil)
		e.text("Гав")
		require.Equal(t, "white:png:ph1+«Гав»", e.api.lastText(t).photo)
	})
}

// An emoji alone is for the album that asks for one; any other text, and an emoji
// no album waits for, is for the sticker.
func TestStyle_typedTextAndAnAlbum(t *testing.T) {
	e := newAlbumEnv(t)
	e.previewOf("alone", "🔥")
	e.choose(styleIt, addTextIt)
	e.album("g", 1, 2)

	e.text("😎")
	e.timer.fire()
	require.Equal(t, []string{"alone", "f1", "f2"}, e.conv.Rendered())
	require.Equal(t, [][]string{{"😎"}, {"😎"}}, e.emoji())
	e.text("😎")
	require.Contains(t, e.api.lastText(t).form["text"], "Этих символов нет в моём шрифте: 😎")

	e.album("h", 3, 4)
	e.text("Мяу 😎")
	require.Contains(t, e.api.lastText(t).form["text"], "Этих символов нет в моём шрифте: 😎")
	e.text("Мяу")
	require.Equal(t, "white:png:alone+«Мяу»", e.api.lastText(t).photo)
	e.text("🔥")
	require.Contains(t, e.api.lastText(t).form["text"], "Добавить этот стикер в пак?\nЭмодзи: 🔥", "its preview asked last")
}

// A button left from an earlier screen, or tapped twice, changes nothing.
func TestStyle_staleTaps(t *testing.T) {
	e := newStyleEnv(t)
	first := e.previewOf("ph1", "🔥")
	screen := e.choose(styleIt)
	e.press(first.named(t, addIt))
	require.Contains(t, e.lastToast(), "недоступно", "the look is being chosen")

	outlined := e.choose(thinIt)
	for _, label := range []string{thinIt, thickIt, addTextIt} {
		e.press(screen.named(t, label))
		require.Contains(t, e.lastToast(), "недоступно", label)
	}
	e.press(first.named(t, addIt))
	require.Contains(t, e.lastToast(), "недоступно", "it is under a sticker without an outline")
	require.Equal(t, outlined, e.api.lastText(t))
	require.Equal(t, []string{"png:ph1", "png:ph1+thin"}, e.conv.made)
	require.Zero(t, e.sets.Count("Upload"))

	e.confirm()
	require.Equal(t, "png:ph1+thin", e.conv.made[2])
	for _, data := range screen.data(t) {
		e.press(data)
		require.Contains(t, e.lastToast(), "недоступно", data)
	}
	require.Equal(t, []int{1}, e.sets.Sizes())
}

// Another choice or a second tap while the sticker is drawn does not change what
// is drawn.
func TestStyle_choiceWhileRendering(t *testing.T) {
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
	for _, data := range screen.data(t) {
		e.press(data)
		require.Contains(t, e.lastToast(), "недоступно", data)
	}
	e.text("😎")
	gate.Release()
	require.NoError(t, awaitReturn(t, returned))

	require.Equal(t, []string{"png:ph1", "png:ph1+thin"}, e.conv.made)
	shown := e.api.lastText(t)
	require.Equal(t, "tinted:png:ph1+thin", shown.photo)
	require.Contains(t, shown.form["text"], "Эмодзи: 😎")
}

// What went wrong for a while does not cost the user their choice.
func TestStyle_survivesFailures(t *testing.T) {
	limited := &stickerbot.RateLimitedError{RetryAfter: 1e9}
	const outlined = "tinted:png:ph1+thin"
	tests := []struct {
		name string
		act  func(e styleEnv) // up to a preview
		want string           // the preview
	}{
		{"render, then retry", func(e styleEnv) {
			e.conv.Script.Fail("Sticker", limited)
			e.choose(styleIt, thinIt)
			e.conv.Script.Fail("Sticker", nil)
			e.choose(retryIt)
		}, outlined},
		{"render, then another emoji", func(e styleEnv) {
			e.conv.Script.Fail("Sticker", limited)
			e.choose(styleIt, thinIt)
			e.conv.Script.Fail("Sticker", nil)
			e.text("🔥")
			require.Equal(e.t, "sendPhoto", e.api.lastText(e.t).method, "below what the user typed")
		}, outlined},
		{"add", func(e styleEnv) {
			e.choose(styleIt, thinIt)
			e.sets.Fail("Upload", errRejected)
			e.confirm()
			e.sets.Fail("Upload", nil)
			require.Equal(e.t, []string{addIt, emojiIt, styleIt, cancelIt}, e.api.lastText(e.t).labels(e.t))
		}, outlined},
		{"photo refused", func(e styleEnv) {
			e.api.script("editMessageMedia", badPhoto())
			e.api.script("sendPhoto", badPhoto())
			text := e.choose(styleIt, thinIt)
			require.Equal(e.t, []string{retryIt, addIt, emojiIt, styleIt, cancelIt}, text.labels(e.t))
			require.NotContains(e.t, text.form["text"], "Прозрачные места", "no picture to speak of")
			require.Equal(e.t, "editMessageText", e.choose(styleIt).method, "the screen does without the photo")
			e.choose(backIt)
		}, outlined},
		{"nothing shown, the photo may have come", func(e styleEnv) {
			e.api.script("editMessageMedia", lostAnswer())
			e.api.script("sendPhoto", serverError())
			e.api.script("sendMessage", serverError())
			e.choose(styleIt, thinIt)
			e.press(e.api.last(e.t, "editMessageMedia").named(e.t, styleIt))
			e.choose(noOutlineIt)
		}, "white:png:ph1"},
		{"nothing shown, the old photo stayed", func(e styleEnv) {
			for _, method := range []string{"editMessageMedia", "sendPhoto", "sendMessage"} {
				e.api.script(method, serverError())
			}
			e.choose(styleIt, thinIt)
			e.text("🔥")
		}, outlined},
		{"a mosaic, and back", func(e styleEnv) {
			e.choose(styleIt, thinIt, emojiIt)
			e.press(e.api.lastText(e.t).button(e.t, "st:m:"))
			require.NotContains(e.t, e.api.lastText(e.t).photo, "thin", "a mosaic has no look of a sticker")
			e.choose(backIt)
			e.text("🔥")
		}, outlined},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newStyleEnv(t)
			e.previewOf("ph1", "🔥")
			tt.act(e)

			require.Equal(t, tt.want, e.api.lastPhoto(), "what the user sees")
			e.confirm()
			require.Equal(t, stickerOf(tt.want), e.conv.made[len(e.conv.made)-1])
			require.Equal(t, [][]string{{"🔥"}}, e.emoji())
			added := e.api.last(t, "sendSticker")
			e.pressOnSticker(e.api.msgID, added.named(t, undoIt))
			require.Empty(t, e.repo.Live(userID), "the addition can be undone")
		})
	}
}
