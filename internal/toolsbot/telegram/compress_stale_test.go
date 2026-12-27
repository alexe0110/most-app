package telegram_test

import (
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/convert"
)

// Two answers at once ask about the format once.
func TestCompress_answeredTwice(t *testing.T) {
	for range 20 {
		e, _ := withNoting(t)
		askedSize(t, e, "a.png")

		var both sync.WaitGroup
		for range 2 {
			both.Go(func() { e.send(text("300")) })
		}
		both.Wait()

		require.Equal(t, []string{"JPG", "PNG", "Назад", "Отмена"}, labels(e.live()))
	}
}

// A size tapped right under the file, without the step of sizes, still works; a format
// before there is a size does nothing.
func TestCompress_codesOutOfPlace(t *testing.T) {
	tests := []struct {
		name, file, code string
		want             []job
		menu             []string // of the live message after it
		toast            string
	}{
		{"a size for a JPG", "a.jpg", "c2", []job{{2 * mb, convert.JPEG}}, []string{again}, ""},
		{"a size for a PNG", "a.png", "c2", nil, []string{"JPG", "PNG", "Назад", "Отмена"}, ""},
		{"a format without a size", "a.png", "aspng", nil, []string{toPDF, compress, info, clean, "Отмена"}, moved},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, jobs := withNoting(t)
			e.sendImage(tt.file, 3*mb)
			tap := e.press(e.live(), "Отмена")
			tap.CallbackQuery.Data = strings.Replace(tap.CallbackQuery.Data, ":x:", ":"+tt.code+":", 1)

			e.send(tap)

			require.Equal(t, tt.toast, e.toast())
			require.ElementsMatch(t, tt.want, *jobs)
			require.Equal(t, tt.menu, labels(e.live()))
		})
	}
}

// A button of a screen left behind, for a size or a format, does nothing.
func TestCompress_staleButtons(t *testing.T) {
	e, jobs := withNoting(t)
	e.sendImage("a.png", 3*mb)
	e.tap(compress)
	sizes := e.live()
	e.tap("1\u00a0МБ")
	formats := e.live()

	e.send(e.press(sizes, "2\u00a0МБ"))
	require.Equal(t, moved, e.toast(), "the size is chosen already")
	e.tap("Назад")
	e.send(e.press(formats, "PNG"))
	require.Equal(t, moved, e.toast(), "after Back")
	e.sendImage("b.png", 3*mb) // the same message id: Telegram delivered it twice
	e.send(e.file(2, "c.jpg", "image/jpeg", []byte("image"), 3*mb))
	e.send(e.press(formats, "PNG"))
	require.Equal(t, moved, e.toast(), "after another file")

	require.Empty(t, *jobs)
	require.Empty(t, e.files.all())
}

// A format tapped twice compresses once.
func TestCompress_formatTappedTwice(t *testing.T) {
	for range 20 {
		e, jobs := withNoting(t)
		e.sendImage("a.png", 3*mb)
		e.tap(compress)
		e.tap("1\u00a0МБ")
		tap := e.press(e.live(), "PNG")

		var both sync.WaitGroup
		for range 2 {
			both.Go(func() { e.send(tap) })
		}
		both.Wait()

		require.Equal(t, []job{{mb, convert.PNG}}, *jobs)
		require.Equal(t, []string{"done"}, e.outcomes())
	}
}

// A JPG size answered twice at once compresses once.
func TestCompress_answeredTwiceWithoutFormats(t *testing.T) {
	for range 20 {
		e, jobs := withNoting(t)
		askedSize(t, e, "a.jpg")

		var both sync.WaitGroup
		for range 2 {
			both.Go(func() { e.send(text("300")) })
		}
		both.Wait()

		require.Equal(t, []job{{300 << 10, convert.JPEG}}, *jobs)
		require.Equal(t, []string{"done"}, e.outcomes())
	}
}

// What comes after the question ends it: the number is not taken for a size any more.
func TestCompress_questionAbandoned(t *testing.T) {
	tests := []struct {
		name  string
		leave func(e *env)
	}{
		{"/cancel", func(e *env) { e.send(text("/cancel")) }},
		{"the button of cancel", func(e *env) { e.tap("Отмена") }},
		{"Back", func(e *env) { e.tap("Назад") }},
		{"another file", func(e *env) { e.send(e.file(2, "b.png", "image/png", []byte("image"), 3*mb)) }},
		{"a PDF", func(e *env) { e.send(e.pdf(2, 100, 110)) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, jobs := withNoting(t)
			askedSize(t, e, "a.jpg")

			tt.leave(e)
			e.send(text("300"))

			require.True(t, strings.HasPrefix(e.last().text, unknownOn), e.last().text)
			require.Empty(t, *jobs)
			require.Empty(t, e.files.all())
		})
	}
}

// The draft changes while the question about the format is on its way: its buttons are
// taken off at once.
func TestCompress_changedWhileAskingFormat(t *testing.T) {
	tests := []struct {
		name   string
		change func(e *env)
		live   []string // of the only live message, nil for none
	}{
		{"canceled", func(e *env) { e.send(text("/cancel")) }, nil},
		{"another file", func(e *env) { e.send(e.file(2, "b.jpg", "image/jpeg", []byte("image"), 3*mb)) },
			[]string{"Собрать PDF", "Отмена"}}, // the two are pages of one PDF
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, jobs := withNoting(t)
			askedSize(t, e, "a.png")
			var once atomic.Bool
			e.api.on["sendMessage"] = func(*http.Request) {
				if once.CompareAndSwap(false, true) {
					tt.change(e)
				}
			}

			e.send(text("300"))

			if tt.live == nil {
				for _, m := range e.messages() {
					require.Empty(t, m.buttons, m.text)
				}
			} else {
				require.ElementsMatch(t, tt.live, labels(e.live()))
			}
			require.Empty(t, *jobs)
		})
	}
}
