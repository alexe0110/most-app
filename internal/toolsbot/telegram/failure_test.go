package telegram_test

import (
	"errors"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/admission"
)

func TestFailure_keepsDraft(t *testing.T) {
	const refused = `{"ok":false,"error_code":400,"description":"Bad Request: file is wrong"}`
	tests := []struct {
		name    string
		setup   func(t *testing.T, e *env)
		undo    func(e *env)
		want    string
		outcome string
	}{
		{"no download", func(_ *testing.T, e *env) { e.files.err = errors.New("down") }, func(e *env) { e.files.err = nil }, "Не смог скачать", "download_failed"},
		{"broken pictures", func(_ *testing.T, e *env) { e.files.data["file-id-2"] = []byte("text") }, func(e *env) { e.files.data["file-id-2"] = e.files.data["file-id-1"] },
			"PDF не собрал: одну из картинок", "unsupported"},
		{"an unknown size turned out too large", func(_ *testing.T, e *env) { e.files.data["file-id-2"] = make([]byte, 20*mb) },
			func(e *env) { e.files.data["file-id-2"] = e.files.data["file-id-1"] }, "Файлы вместе больше 20\u00a0МБ", "too_large"},
		{"refused by Telegram", func(_ *testing.T, e *env) { e.api.answers["sendDocument"] = refused }, func(e *env) { delete(e.api.answers, "sendDocument") },
			"Результат готов, но отправить не вышло", "not_sent"},
		{"too often", func(t *testing.T, e *env) {
			for range 8 {
				_, release, err := e.media.Acquire(t.Context(), strconv.FormatInt(userTg, 10), admission.Batch)
				require.NoError(t, err)
				release()
			}
		}, func(*env) { time.Sleep(15 * time.Second) }, "Слишком много обработок подряд. Подожди 15\u00a0секунд", "rate"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newEnv(t, photosOn()...)
				e.send(e.picture(1, 20, 40))
				e.send(e.picture(2, 20, 40))
				tt.setup(t, e)

				e.tap("Собрать PDF")

				require.Contains(t, e.live().text, tt.want)
				require.Equal(t, []string{"Собрать PDF", "Отмена"}, labels(e.live()))
				require.Equal(t, []string{tt.outcome}, e.outcomes(), "no retry of its own")

				tt.undo(e)
				e.tap("Собрать PDF")
				require.Equal(t, []string{tt.outcome, "done"}, e.outcomes())
			})
		})
	}
}

// No answer to the upload: the file may be in the chat, so it is not sent again
// until the user asks.
func TestDelivery_unknown(t *testing.T) {
	e := newEnv(t, photosOn()...)
	e.send(e.picture(1, 20, 40))
	e.api.answers["sendDocument"] = `{"ok":false,"error_code":502,"description":"Bad Gateway"}`
	e.tap("PDF")

	require.Equal(t, "Не знаю, дошёл ли результат: ответа от Telegram нет. Проверь чат. Если его нет, нажми «Ещё раз».", e.live().text)
	require.Equal(t, []string{"delivery_unknown"}, e.outcomes())

	delete(e.api.answers, "sendDocument")
	e.tap("Ещё раз")
	e.tap("PDF")
	require.Equal(t, []string{"delivery_unknown", "done"}, e.outcomes())
}

// Whatever an operation is, it ends before its handler has to, so the user still gets
// the outcome.
func TestOperation_outOfTime(t *testing.T) {
	image := func(e *env) *models.Update { return e.picture(1, 20, 40) }
	pdf := func(e *env) *models.Update { return e.pdf(1, 100, 110) }
	for button, send := range map[string]func(*env) *models.Update{"PDF": image, keep: pdf, info: pdf} {
		t.Run(button, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newEnv(t, everythingOn()...)
				e.conv = stuck{}
				e.restart()
				e.send(send(e))
				menu := labels(e.live())

				e.tap(button)

				require.Contains(t, e.live().text, "Не успел: обработка заняла слишком много времени")
				require.Equal(t, menu, labels(e.live()))
				require.Equal(t, []string{"timeout"}, e.outcomes())
			})
		})
	}
}

func TestBusy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, photosOn()...)
		_, release, err := e.media.Acquire(t.Context(), "another", admission.Single)
		require.NoError(t, err)
		e.send(e.picture(1, 20, 40))

		e.tap("PDF")

		require.Contains(t, e.live().text, "Сейчас много файлов в обработке.")
		require.Empty(t, e.files.all())
		release()
		e.tap("PDF")
		require.Equal(t, []string{"busy", "done"}, e.outcomes())
	})
}
