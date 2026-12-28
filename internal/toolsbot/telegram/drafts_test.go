package telegram_test

import (
	"net/http"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/toolsbot"
)

const (
	gone  = "Этот файл я уже не помню. Пришли его ещё раз"
	moved = "Кнопка устарела. Нажми кнопку в последнем сообщении"
)

// tg handles updates in parallel: one tap of many starts the operation.
func TestDraft_concurrentTaps(t *testing.T) {
	e := newEnv(t, photosOn()...)
	e.send(e.picture(1, 20, 40))
	tapped := e.press(e.live(), toPDF)

	var taps sync.WaitGroup
	for range 16 {
		taps.Go(func() { e.send(tapped) })
	}
	taps.Wait()

	require.Equal(t, []string{"done"}, e.outcomes())
	require.Len(t, e.files.all(), 1)
}

func TestDraft_concurrentPhotos(t *testing.T) {
	for range 20 {
		e := newEnv(t, photosOn()...)
		var updates []*models.Update
		for i := range 8 {
			updates = append(updates, e.picture(i+1, 8, 8))
		}
		var sent sync.WaitGroup
		for _, u := range updates {
			sent.Go(func() { e.send(u) })
		}
		sent.Wait()

		require.Contains(t, e.live().text, "В PDF будет 8\u00a0страниц")
	}
}

// A tap races with one more photo: the operation takes what its button described
// or nothing.
func TestDraft_tapAgainstPhoto(t *testing.T) {
	for range 20 {
		e := newEnv(t, photosOn()...)
		e.send(e.picture(1, 20, 40))
		tapped, more := e.press(e.live(), toPDF), e.picture(2, 20, 40)

		var both sync.WaitGroup
		both.Go(func() { e.send(tapped) })
		both.Go(func() { e.send(more) })
		both.Wait()

		if len(e.outcomes()) == 0 {
			require.Empty(t, e.files.all())
			continue
		}
		require.Equal(t, []string{"file-id-1"}, e.files.all())
	}
}

// The operation's draft is replaced by a new one, and then it fails or is stopped
// by its own button: the new draft stays as it was.
func TestDraft_replacedWhileRunning(t *testing.T) {
	tests := []struct {
		name    string
		broken  error // of the download of the running operation
		end     func(e *env, progress posted, letGo func())
		want    string // what the old message says
		outcome string
	}{
		{"it fails", http.ErrServerClosed, func(_ *env, _ posted, letGo func()) { letGo() }, "Не смог скачать", "download_failed"},
		{"stopped by its button", nil, func(e *env, progress posted, _ func()) {
			e.send(e.press(progress, "Отмена"))
			synctest.Wait()
		}, "Остановил обработку", "canceled"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newEnv(t, photosOn()...)
				e.send(e.picture(1, 20, 40))
				e.files.err = tt.broken
				letGo := blocked(t, e, toPDF)
				progress := e.live()
				e.send(e.picture(2, 40, 20))
				menu := e.last()

				tt.end(e, progress, letGo)

				require.Equal(t, []string{tt.outcome}, e.outcomes())
				require.Contains(t, e.messages()[0].text, tt.want)
				require.Equal(t, menu, e.live())
			})
		})
	}
}

// A photo arrives while the bot tells how the operation ended: still only one
// message has buttons.
func TestDraft_photoWhileFailureShown(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(e *env)
		method  string // the photo comes during its call number nth
		nth     int
		want    string // the message with buttons
		outcome string
	}{
		// The first edit says «Обрабатываю».
		{"a failure", func(e *env) { e.files.data["file-id-1"] = []byte("text") }, "editMessageText", 2, "Что сделать с фото?", "unsupported"},
		{"nobody knows if the file has arrived", func(e *env) {
			e.api.answers["sendDocument"] = `{"ok":false,"error_code":502,"description":"Bad Gateway"}`
		}, "editMessageText", 2, "Что сделать с фото?", "delivery_unknown"},
		{"the file itself", func(*env) {}, "sendDocument", 1, "Что сделать с фото?", "done"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, photosOn()...)
			e.send(e.picture(1, 20, 40))
			more := e.picture(2, 20, 40)
			tt.setup(e)
			var calls int
			e.api.on[tt.method] = func(*http.Request) {
				if calls++; calls == tt.nth {
					e.send(more)
				}
			}

			e.tap(toPDF)

			require.Equal(t, []string{tt.outcome}, e.outcomes())
			require.Contains(t, e.live().text, tt.want)
		})
	}
}

// The file is in the chat, but the bot has no answer from Telegram yet: the button
// under the file waits for the end of the operation.
func TestDraft_againWhileSending(t *testing.T) {
	e := newEnv(t, photosOn()...)
	e.send(e.picture(1, 20, 40))
	e.api.on["sendDocument"] = func(r *http.Request) {
		e.send(e.press(posted{id: 101, buttons: buttonsOf(r)}, again))
		require.Equal(t, "Уже обрабатываю. Остановить — /cancel", e.toast())
	}

	e.tap(toPDF)

	require.Equal(t, []string{"done"}, e.outcomes())
	require.Len(t, e.messages(), 1, "the progress message has gone")
	require.Equal(t, e.result(), e.live())
	e.tap(again)
	require.Equal(t, []string{toPDF, "Отмена"}, labels(e.live()))
}

func TestDraft_againAfterExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, photosOn()...)
		e.send(e.picture(1, 20, 40))
		e.tap(toPDF)
		time.Sleep(15*time.Minute + time.Second)

		e.tap(again)

		require.Equal(t, gone, e.toast())
	})
}

func TestDraft_cancelTappedTwice(t *testing.T) {
	e := newEnv(t, photosOn()...)
	e.send(e.picture(1, 20, 40))
	menu := e.live()
	e.send(e.press(menu, "Отмена"))
	calls := len(e.api.all())

	e.send(e.press(menu, "Отмена"))

	require.Equal(t, gone, e.toast())
	require.Len(t, e.api.all(), calls+1, "only the toast")
}

func TestDraft_photoDeliveredTwice(t *testing.T) {
	e := newEnv(t, photosOn()...)
	u := e.picture(1, 20, 40)
	e.send(u)
	menu := e.live()

	e.send(u)

	require.Len(t, e.api.all(), 1)
	e.files.data["file-id-1"] = []byte("text")
	e.send(e.press(menu, toPDF))
	require.Equal(t, []string{"unsupported"}, e.outcomes())
	failed, calls := e.live(), len(e.api.all())

	e.send(u)

	require.Len(t, e.api.all(), calls, "it is not a new file after a failure either")
	require.Equal(t, failed, e.live())
}

// A part that comes after the operation has started begins a new draft.
func TestAlbum_latePartWhileRunning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, photosOn()...)
		e.send(inAlbum(e.picture(1, 20, 40)))
		e.send(inAlbum(e.picture(2, 20, 40)))
		wait(longerThanAnAlbum)
		menu := e.live()
		letGo := blocked(t, e, "Собрать PDF")

		e.send(inAlbum(e.picture(3, 40, 20)))
		wait(longerThanAnAlbum)
		late := e.last()
		letGo()

		require.Equal(t, []string{"done"}, e.outcomes())
		require.Equal(t, []string{"file-id-1", "file-id-2"}, e.files.all())
		require.Equal(t, late, e.live())
		e.send(e.press(menu, "Собрать PDF"))
		require.Equal(t, moved, e.toast())
	})
}

// An album gets one answer, a refusal too: a late part adds nothing to it.
func TestAlbum_latePartOfRefused(t *testing.T) {
	pdf := func(msg int) func(*env) *models.Update {
		return func(e *env) *models.Update { return e.file(msg, "a.pdf", "application/pdf", nil, 1) }
	}
	picture := func(msg int) func(*env) *models.Update {
		return func(e *env) *models.Update { return e.picture(msg, 20, 40) }
	}
	film := func(*env) *models.Update { return message(video) }
	compress := []toolsbot.Operation{toolsbot.OpCompress}
	tests := []struct {
		name  string
		ops   []toolsbot.Operation
		parts []func(*env) *models.Update // the last one is late
	}{
		{"files", photosOn(), []func(*env) *models.Update{pdf(1), pdf(2), pdf(3)}},
		{"a photo after files", photosOn(), []func(*env) *models.Update{pdf(1), pdf(2), picture(3)}},
		{"a photo after videos", photosOn(), []func(*env) *models.Update{film, film, picture(3)}},
		{"a video of an album in the draft", photosOn(), []func(*env) *models.Update{picture(1), picture(2), film}},
		{"a photo, only one is worked on", compress, []func(*env) *models.Update{picture(1), picture(2), picture(3)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newEnv(t, tt.ops...)
				late := len(tt.parts) - 1
				for _, u := range tt.parts[:late] {
					e.send(inAlbum(u(e)))
				}
				wait(longerThanAnAlbum)
				require.Len(t, e.api.all(), 1)

				e.send(inAlbum(tt.parts[late](e)))
				wait(longerThanAnAlbum)

				require.Len(t, e.api.all(), 1)
			})
		})
	}
}

// The second tap on a button does nothing: no download, no message, no operation.
func TestDraft_doubleTap(t *testing.T) {
	pdf := func(e *env) { e.send(e.pdf(1, 100, 110)) }
	picture := func(e *env) { e.send(e.file(1, "a.png", "image/png", fixture(e.t, "text.png"), 3*mb)) }
	tests := []struct {
		name   string
		send   func(*env)
		before []string // taps that lead to the button
		button string
	}{
		{"rotate", pdf, nil, "Повернуть"},
		{"an angle", pdf, []string{"Повернуть"}, "90°"},
		{"keep", pdf, nil, keep},
		{"drop", pdf, nil, drop},
		{"back", pdf, []string{"Повернуть"}, "Назад"},
		{"compress", picture, nil, compress},
		{"a size", picture, []string{compress}, "1\u00a0МБ"},
		{"a size of one's own", picture, []string{compress}, ownSize},
		{"a format", picture, []string{compress, "1\u00a0МБ"}, "PNG"},
		{"back to the sizes", picture, []string{compress, "1\u00a0МБ"}, "Назад"},
		{"merge", func(e *env) { pdf(e); e.send(e.pdf(2, 100)) }, nil, "Склеить"},
		{"info", pdf, nil, info},
		{"clean", func(e *env) { e.document("word.pdf") }, nil, clean},
		{"clean on the screen", func(e *env) { e.document("word.pdf") }, []string{info}, clean},
		{"to the actions", pdf, []string{info}, "К действиям"},
		{"another action after a failure", func(e *env) { e.send(e.file(1, "a.pdf", "application/pdf", []byte("text"), 0)) }, []string{keep}, "Повернуть"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, everythingOn()...)
			tt.send(e)
			for _, label := range tt.before {
				e.tap(label)
			}
			tapped := e.live()
			e.send(e.press(tapped, tt.button))
			calls, downloads, outcomes := len(e.api.all()), len(e.files.all()), e.outcomes()

			e.send(e.press(tapped, tt.button))

			require.Equal(t, moved, e.toast())
			require.Len(t, e.api.all(), calls+1, "only the toast")
			require.Len(t, e.files.all(), downloads)
			require.Equal(t, outcomes, e.outcomes())
		})
	}
}
