package telegram_test

import (
	"strings"
	"testing"
	"testing/synctest"

	"github.com/go-telegram/bot/models"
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
	e.send(e.press(old, toPDF))
	require.Equal(t, "Кнопка устарела. Нажми кнопку в последнем сообщении", e.toast())
	e.send(e.press(e.last(), toPDF))
	require.Equal(t, []string{"done"}, e.outcomes())

	e.ops = nil // the operations are turned off
	result := e.result()
	e.restart()
	e.send(e.press(result, again))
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

// The same for the screens of PDFs, of metadata and of compressing, with the questions.
func TestRestart_screens(t *testing.T) {
	pdf := func(e *env) *models.Update { return e.pdf(1, 100, 110) }
	picture := func(e *env) *models.Update { return e.file(1, "a.png", "image/png", nil, 3*mb) }
	tests := []struct {
		name string
		file func(e *env) *models.Update
		taps []string
	}{
		{"the actions", pdf, nil},
		{"the angles", pdf, []string{"Повернуть"}},
		{"the question about pages", pdf, []string{keep}},
		{"the screen of metadata", pdf, []string{info}},
		{"a result", pdf, []string{"Повернуть", "90°"}},
		{"a failure", func(e *env) *models.Update { return e.file(1, "a.pdf", "application/pdf", []byte("text"), 0) }, []string{keep}},
		{"the sizes", picture, []string{compress}},
		{"the question about the size", picture, []string{compress, ownSize}},
		{"the formats", picture, []string{compress, "1\u00a0МБ"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, everythingOn()...)
			e.send(tt.file(e))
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
