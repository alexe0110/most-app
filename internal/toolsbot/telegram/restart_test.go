package telegram_test

import (
	"strings"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"
)

// A restart forgets the drafts: their buttons say to send the file again, and the
// file sent again works. The new process does not take an old button for its own.
func TestRestart_draft(t *testing.T) {
	e := newEnv(t, photosOn()...)
	e.send(e.picture(1, 20, 40))
	old := e.live()

	e.restart()
	for _, label := range labels(old) {
		e.send(e.press(old, label))
		require.Equal(t, "Этот файл я уже не помню. Пришли его ещё раз", e.toast())
	}
	require.Empty(t, e.files.all())

	e.send(e.picture(1, 20, 40))
	e.send(e.press(old, "PDF"))
	require.Equal(t, "Кнопка устарела. Нажми кнопку в последнем сообщении", e.toast())
	e.send(e.press(e.last(), "PDF"))
	require.Equal(t, []string{"done"}, e.outcomes())

	e.ops = nil // the operations are turned off
	result := e.result()
	e.restart()
	e.send(e.press(result, "Ещё раз"))
	require.Equal(t, "Эта кнопка не работает. Список команд — в /help", e.toast())
}

// With the operations off the bot remembers only the albums that are arriving or
// were just answered. A restart forgets them, which costs at most one more answer.
func TestRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t)
		e.send(part("alb", photo))
		wait(longerThanAnAlbum)
		require.Len(t, e.api.all(), 1)

		e.restart()
		e.send(part("alb", photo))
		wait(longerThanAnAlbum)
		require.Len(t, e.api.all(), 2, "the rest of the album is an album of its own")

		e.send(text("/cancel"))
		calls := e.api.all()
		require.Len(t, calls, 3)
		require.True(t, strings.HasPrefix(calls[2].text, cancelled), "there is still nothing to cancel")
	})
}

// The same for the screens of PDFs and of metadata, with the question about the pages.
func TestRestart_screens(t *testing.T) {
	pdf := func(e *env) { e.send(e.pdf(1, 100, 110)) }
	tests := []struct {
		name string
		taps []string
	}{
		{"the actions", nil},
		{"the angles", []string{"Повернуть"}},
		{"the question", []string{keep}},
		{"the screen of metadata", []string{info}},
		{"a result", []string{"Повернуть", "90°"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, everythingOn()...)
			pdf(e)
			for _, label := range tt.taps {
				e.tap(label)
			}
			old, downloads := e.live(), len(e.files.all())

			e.restart()

			for _, label := range labels(old) {
				e.send(e.press(old, label))
				require.Equal(t, gone, e.toast(), label)
			}
			e.send(text("1"))
			require.True(t, strings.HasPrefix(e.last().text, unknownOn), e.last().text)
			require.Len(t, e.files.all(), downloads)
		})
	}
}
