package telegram_test

import (
	"context"
	"net/http"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/admission"
)

func TestCancel(t *testing.T) {
	command := func(e *env) { e.send(text("/cancel")) }
	button := func(e *env) { e.tap("Отмена") }
	tests := []struct {
		name    string
		running bool
		cancel  func(*env)
		want    string // the answer to the cancel
	}{
		{"a draft by the command", false, command, dropped},
		{"a draft by the button", false, button, dropped},
		{"an operation by the command", true, command, "Останавливаю обработку."},
		{"an operation by the button", true, button, "Остановил обработку."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newEnv(t, photosOn()...)
				e.send(e.picture(1, 20, 40))
				menu := e.live()
				if tt.running {
					blocked(t, e, toPDF)
				}

				tt.cancel(e)
				synctest.Wait()

				require.Contains(t, e.last().text, tt.want)
				for _, m := range e.messages() {
					require.Empty(t, m.buttons)
					require.Empty(t, m.name, "no result")
				}
				if tt.running {
					require.Equal(t, []string{"canceled"}, e.outcomes())
				}
				e.send(e.press(menu, toPDF))
				require.Equal(t, "Этот файл я уже не помню. Пришли его ещё раз", e.toast())

				// The slot is free: another file is processed at once.
				e.files.block = nil
				e.send(e.picture(2, 20, 40))
				e.tap(toPDF)
				require.NotEmpty(t, e.result().data)
			})
		})
	}
}

func TestCancel_beforeSending(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, e *env) (undo func())
	}{
		{"waiting for a slot", func(t *testing.T, e *env) func() {
			_, release, err := e.media.Acquire(t.Context(), "another", admission.Single)
			require.NoError(t, err)
			return release
		}},
		{"downloading", func(_ *testing.T, e *env) func() {
			e.files.block = func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
			return func() { e.files.block = nil }
		}},
		{"converting", func(_ *testing.T, e *env) func() {
			e.conv = stuck{}
			e.restart()
			return func() { e.conv = nil; e.restart() }
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newEnv(t, photosOn()...)
				undo := tt.setup(t, e)
				e.send(e.picture(1, 20, 40))
				go e.send(e.press(e.last(), toPDF))
				synctest.Wait()

				e.send(text("/cancel"))
				synctest.Wait()

				require.Equal(t, []string{"canceled"}, e.outcomes())
				for _, m := range e.messages() {
					require.Empty(t, m.name, "no result")
				}
				undo()
				e.send(e.picture(2, 20, 40))
				e.tap(toPDF)
				require.Equal(t, []string{"canceled", "done"}, e.outcomes(), "the slot is free")
			})
		})
	}
}

// A cancel that catches the upload cannot tell whether the file has arrived.
func TestCancel_whileSending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, photosOn()...)
		e.send(e.picture(1, 20, 40))
		e.api.on["sendDocument"] = func(r *http.Request) { <-r.Context().Done() }
		go e.send(e.press(e.live(), toPDF))
		synctest.Wait()

		e.send(text("/cancel"))
		synctest.Wait()

		require.Equal(t, "⚠️ <b>Не знаю, дошёл ли результат</b>\nОтвета от Telegram нет. Проверь чат: если результата там нет, пришли файл ещё раз.", e.messages()[0].text)
		require.Equal(t, []string{"delivery_unknown"}, e.outcomes())
	})
}
