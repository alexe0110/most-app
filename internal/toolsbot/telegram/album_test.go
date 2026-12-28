package telegram_test

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

// wait lets the timers of the next d run to the end.
func wait(d time.Duration) {
	time.Sleep(d) // on the fake clock of synctest
	synctest.Wait()
}

// longerThanAnAlbum is past the quiet time after a part.
const longerThanAnAlbum = 2 * time.Second

func TestAlbum_oneAnswer(t *testing.T) {
	photos := []func(*models.Message){photo, photo, photo}
	tests := []struct {
		name  string
		parts []func(*models.Message)
		want  string
	}{
		{"photos", photos, noFiles},
		{"ten photos, the largest album", slices.Repeat(photos[:1], 10), noFiles},
		{"files", []func(*models.Message){document, document}, noFiles},
		{"a photo among videos", []func(*models.Message){video, photo, video}, noFiles},
		{"videos only", []func(*models.Message){video, video}, otherMedia},
		{"a single part", photos[:1], noFiles},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newEnv(t)
				var parts sync.WaitGroup
				for _, fill := range tt.parts {
					parts.Go(func() { e.send(part("alb", fill)) }) // tg handles updates in parallel
				}
				parts.Wait()
				require.Empty(t, e.api.all(), "no answer while the album may be arriving")

				wait(longerThanAnAlbum)

				calls := e.api.all()
				require.Len(t, calls, 1)
				require.True(t, strings.HasPrefix(calls[0].text, tt.want), calls[0].text)

				e.send(part("alb", photo))
				wait(longerThanAnAlbum)
				require.Len(t, e.api.all(), 1, "a late part gets no second answer")
			})
		})
	}
}

func TestAlbum_eachIsAnswered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t)
		other := part("alb", photo) // the same id in another chat is another album
		other.Message.Chat.ID++

		e.send(part("alb", photo))
		e.send(part("alb-2", photo))
		e.send(other)
		e.send(text("/help"))
		require.Len(t, e.api.all(), 1, "a command is answered at once")

		wait(longerThanAnAlbum)

		require.Len(t, e.api.all(), 4)
	})
}

func TestAlbum_pages(t *testing.T) {
	tests := []struct {
		name  string
		ops   []toolsbot.Operation
		parts func(e *env) []*models.Update // in the order of arrival
		want  string                        // what the only answer says
		live  bool                          // the answer has buttons
	}{
		{"photos out of order", photosOn(), func(e *env) []*models.Update {
			return []*models.Update{e.picture(3, 40, 40), e.picture(1, 20, 40), e.picture(2, 40, 20)}
		}, "🖼️ <b>В PDF будет 3\u00a0страницы</b>\nСоберу в том порядке, в котором ты прислал фото.\n\nМожно прислать ещё, до 20\u00a0страниц, или нажать «Собрать PDF».", true},
		{"a single part", photosOn(), func(e *env) []*models.Update { return []*models.Update{e.picture(1, 20, 40)} }, "🖼️ <b>Что сделать с фото?</b>", true},
		{"the same part twice", photosOn(), func(e *env) []*models.Update {
			return []*models.Update{e.picture(1, 20, 40), e.picture(1, 20, 40), e.picture(2, 20, 40)}
		}, "🖼️ <b>В PDF будет 2\u00a0страницы</b>\nСоберу в том порядке, в котором ты прислал фото.\n\nМожно прислать ещё, до 20\u00a0страниц, или нажать «Собрать PDF».", true},
		{"some parts are not taken", photosOn(), func(e *env) []*models.Update {
			return []*models.Update{
				e.picture(1, 20, 40), message(video), message(video), e.file(4, "a.heic", "image/heic", nil, 1),
				e.file(5, "big.jpg", "image/jpeg", nil, tg.MaxFileBytes+1),
			}
		}, "Не взял 1\u00a0файл: больше 20\u00a0МБ, такие Telegram мне не отдаёт.\n\n" +
			"Не взял 1\u00a0файл: HEIC, HEIF и AVIF я не читаю. Пришли в JPG, PNG или WEBP.\n\n" +
			"Не взял 2\u00a0файла: обрабатываю только JPG, PNG и WEBP.\n\n🖼️ <b>Что сделать с фото?</b>", true},
		{"nothing is taken", photosOn(), func(e *env) []*models.Update {
			return []*models.Update{e.file(1, "a.pdf", "application/pdf", nil, 1), e.file(2, "b.pdf", "application/pdf", nil, 1)}
		}, "Не взял 2\u00a0файла: обрабатываю только JPG, PNG и WEBP.\n\nЧто я умею", false},
		{"PDFs out of order", pdfsOn(), func(e *env) []*models.Update {
			return []*models.Update{e.pdf(2, 100), e.pdf(1, 100)}
		}, "📄 <b>Склею 2\u00a0файла</b>\nВ том порядке, в котором ты их прислал.\n\nМожно прислать ещё, до 20\u00a0файлов, или нажать «Склеить».", true},
		{"several PDFs without merging", []toolsbot.Operation{toolsbot.OpPDFRotate}, func(e *env) []*models.Update {
			return []*models.Update{e.pdf(2, 100), e.pdf(1, 100)}
		}, "Несколько таких файлов сразу я не обрабатываю.", false},
		{"videos only", photosOn(), func(*env) []*models.Update { return []*models.Update{message(video), message(video)} }, otherMediaOn, false},
		{"several photos without PDF", []toolsbot.Operation{toolsbot.OpCompress}, func(e *env) []*models.Update {
			return []*models.Update{e.picture(1, 20, 40), e.picture(2, 20, 40)}
		}, "Несколько таких файлов сразу", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newEnv(t, tt.ops...)
				for _, u := range tt.parts(e) {
					e.send(inAlbum(u))
				}
				wait(longerThanAnAlbum)

				require.Len(t, e.api.all(), 1, "one answer and no download")
				require.Empty(t, e.files.all())
				require.True(t, strings.HasPrefix(e.last().text, tt.want), e.last().text)
				require.Equal(t, tt.live, len(e.last().buttons) > 0)
			})
		})
	}
}

// A part that comes after the answer is one more page, even if an operation on the
// others has ended meanwhile.
func TestAlbum_latePart(t *testing.T) {
	tests := []struct {
		name     string
		meantime func(e *env)
	}{
		{"nothing was done", func(*env) {}},
		{"a failure", func(e *env) {
			e.files.err = errors.New("down")
			e.tap("Собрать PDF")
			e.files.err = nil
		}},
		{"a result", func(e *env) { e.tap("Собрать PDF") }},
		{"a result to be worked on again", func(e *env) { e.tap("Собрать PDF"); e.tap(again) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newEnv(t, photosOn()...)
				e.send(inAlbum(e.picture(3, 60, 20)))
				e.send(inAlbum(e.picture(1, 20, 60)))
				wait(longerThanAnAlbum)
				tt.meantime(e)
				before := len(e.files.all())

				e.send(inAlbum(e.picture(2, 40, 40)))
				wait(longerThanAnAlbum)

				require.Contains(t, e.live().text, "<b>В PDF будет 3\u00a0страницы</b>")
				e.tap("Собрать PDF")
				require.Equal(t, []string{"file-id-1", "file-id-2", "file-id-3"}, e.files.all()[before:])
			})
		})
	}
}

// A late part of an album does not get into the files of another attempt.
func TestAlbum_latePartOfReplaced(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, everythingOn()...)
		e.send(inAlbum(e.picture(1, 20, 60)))
		e.send(inAlbum(e.picture(2, 20, 60)))
		wait(longerThanAnAlbum)
		e.send(e.pdf(4, 100)) // of another kind
		e.send(e.file(5, "a.png", "image/png", []byte("text"), 0))
		e.tap(toPDF)
		require.Equal(t, []string{"unsupported"}, e.outcomes())

		e.send(inAlbum(e.picture(3, 40, 40)))
		wait(longerThanAnAlbum)

		require.Contains(t, e.live().text, "Что сделать с фото?")
	})
}

// Parts that keep coming do not put the answer off for good.
func TestAlbum_endsWhileArriving(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t)
		for range 30 {
			e.send(part("alb", photo))
			wait(time.Second)
		}
		wait(longerThanAnAlbum)
		require.Len(t, e.api.all(), 1)
	})
}

// /cancel takes back an album that is still arriving, with its parts to come.
func TestAlbum_canceled(t *testing.T) {
	tests := []struct {
		name     string
		ops      []toolsbot.Operation
		before   func(t *testing.T, e *env)
		want     string
		answered bool // the album is answered all the same
	}{
		{"an album only", photosOn(), func(*testing.T, *env) {}, dropped, false},
		{"with a draft", photosOn(), func(_ *testing.T, e *env) { e.send(e.picture(10, 20, 40)) }, dropped, false},
		{"with an operation", photosOn(), func(t *testing.T, e *env) {
			e.send(e.picture(10, 20, 40))
			blocked(t, e, toPDF)
		}, "Останавливаю обработку.", false},
		{"nothing is remembered with the operations off", nil, func(*testing.T, *env) {}, "Отменять нечего", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newEnv(t, tt.ops...)
				tt.before(t, e)
				e.send(inAlbum(e.picture(1, 20, 40)))
				e.send(inAlbum(e.picture(2, 20, 40)))

				e.send(text("/cancel"))
				synctest.Wait()

				require.Contains(t, e.last().text, tt.want)
				sent := len(e.messages())
				e.send(inAlbum(e.picture(3, 20, 40)))
				wait(longerThanAnAlbum)
				require.Equal(t, tt.answered, len(e.messages()) > sent)
				for _, m := range e.messages() {
					require.Empty(t, m.buttons)
				}
			})
		})
	}
}
