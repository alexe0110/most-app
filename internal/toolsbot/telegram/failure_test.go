package telegram_test

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/toolsbot"
	"github.com/alexe0110/most-app/internal/toolsbot/engine"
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
	e.tap(toPDF)

	require.Equal(t, "⚠️ <b>Не знаю, дошёл ли результат</b>\nОтвета от Telegram нет. Проверь чат: если результата там нет, нажми «Обработать ещё».", e.live().text)
	require.Equal(t, []string{"delivery_unknown"}, e.outcomes())

	delete(e.api.answers, "sendDocument")
	e.tap(again)
	e.tap(toPDF)
	require.Equal(t, []string{"delivery_unknown", "done"}, e.outcomes())
}

// The progress message goes only after a delivery Telegram has confirmed, and the file
// is uploaded once.
func TestDelivery_progressStays(t *testing.T) {
	for name, answer := range map[string]string{
		"refused":   `{"ok":false,"error_code":400,"description":"Bad Request: file is wrong"}`,
		"no answer": `{"ok":false,"error_code":502,"description":"Bad Gateway"}`,
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, photosOn()...)
			e.send(e.picture(1, 20, 40))
			e.api.answers["sendDocument"] = answer

			e.tap(toPDF)

			calls := map[string]int{}
			for _, c := range e.api.all() {
				calls[c.method]++
			}
			require.Equal(t, 1, calls["sendDocument"])
			require.Zero(t, calls["deleteMessage"])
			require.NotContains(t, e.live().text, "Готово")
		})
	}
}

// Whatever an operation is, it ends before its handler has to, so the user still gets
// the outcome.
func TestOperation_outOfTime(t *testing.T) {
	image := func(e *env) *models.Update { return e.picture(1, 20, 40) }
	pdf := func(e *env) *models.Update { return e.pdf(1, 100, 110) }
	for button, send := range map[string]func(*env) *models.Update{toPDF: image, keep: pdf, info: pdf} {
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

		e.tap(toPDF)

		require.Contains(t, e.live().text, "Сейчас много файлов в обработке.")
		require.Empty(t, e.files.all())
		e.send(e.picture(2, 20, 40))
		require.Contains(t, e.live().text, "В PDF будет 2\u00a0страницы", "nothing was tried: the files are still being collected")
		release()
		e.tap("Собрать PDF")
		require.Equal(t, []string{"busy", "done"}, e.outcomes())
	})
}

// freeSlot requires that neither the process nor the user is held up by an operation.
func freeSlot(t *testing.T, e *env) {
	t.Helper()
	_, release, err := e.media.Acquire(t.Context(), strconv.FormatInt(userTg, 10), admission.Single)
	require.NoError(t, err)
	release()
}

// refusing is a converter whose cleaning ends with err.
type refusing struct {
	toolsbot.Converter
	err error
}

func (r refusing) Clean(context.Context, []byte) (toolsbot.Cleaned, error) {
	return toolsbot.Cleaned{}, r.err
}

// A copy that failed is never sent, and the file can be worked on again.
func TestClean_failedCopy(t *testing.T) {
	tests := []struct {
		err     error
		want    string
		outcome string
		level   string
	}{
		{toolsbot.ErrCleanFailed, "Метаданные убрать не вышло.", "clean_failed", "INFO"},
		{toolsbot.ErrStillDirty, "Убрал не все метаданные", "still_dirty", "WARN"},
		{toolsbot.ErrVerifyFailed, "Очищенная копия не прошла проверку", "verify_failed", "WARN"},
		{toolsbot.ErrResultTooLarge, "Результат вышел слишком большим", "too_large", "INFO"},
	}
	for _, tt := range tests {
		t.Run(tt.outcome, func(t *testing.T) {
			e := newEnv(t, metadataOn()...)
			e.conv = refusing{err: tt.err}
			e.restart()
			e.document("gps.jpg")

			e.tap(clean)

			require.Contains(t, e.live().text, tt.want)
			require.Equal(t, []string{info, clean, "Отмена"}, labels(e.live()))
			require.Equal(t, []string{tt.outcome}, e.outcomes())
			require.Contains(t, e.logs.String(), `"level":"`+tt.level+`","msg":"file operation finished"`)
			require.Len(t, e.messages(), 1, "no copy")
			freeSlot(t, e)
		})
	}
}

// panics is a converter that breaks.
type panics struct{ toolsbot.Converter }

func (panics) Rotate(context.Context, []byte, int) (toolsbot.File, error) { panic("boom") }

func (panics) PageCount(context.Context, []byte) (int, error) { panic("boom") }

// The process lives on after a panic: neither the slot nor the run of the user stays.
func TestOperation_panic(t *testing.T) {
	for name, buttons := range map[string][]string{"operation": {"Повернуть", "90°"}, "count": {keep}} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, everythingOn()...)
			e.conv = panics{engine.Converter{}}
			e.restart()
			e.send(e.pdf(1, 100, 110))

			for _, label := range buttons {
				e.tap(label)
			}

			freeSlot(t, e)
			e.send(e.pdf(2, 100, 110))
			e.send(e.press(e.last(), info))
			require.Equal(t, []string{"done"}, e.outcomes())
		})
	}
}

// Data made up with the token of a live draft cannot run what is switched off.
func TestForgedButton_operationOff(t *testing.T) {
	pdf := func(e *env) { e.send(e.pdf(1, 100, 110)) }
	two := func(e *env) { pdf(e); e.send(e.pdf(2, 100)) }
	picture := func(e *env) { e.send(e.file(1, "a.webp", "image/webp", fixture(e.t, "tiny.webp"), 0)) }
	tests := []struct {
		off   toolsbot.Operation
		send  func(*env)
		codes []string // tapped one after another
	}{
		{toolsbot.OpPhotoPDF, picture, []string{"pdf"}},
		{toolsbot.OpCompress, picture, []string{"c1"}},
		{toolsbot.OpCompress, picture, []string{"size", "c1"}},
		{toolsbot.OpCompress, picture, []string{"size", "own"}},
		{toolsbot.OpCompress, picture, []string{"aspng"}},
		{toolsbot.OpWebPJPG, picture, []string{"jpg"}},
		{toolsbot.OpPDFRotate, pdf, []string{"r90"}},
		{toolsbot.OpPDFRotate, pdf, []string{"rot", "r90"}},
		{toolsbot.OpPDFPages, pdf, []string{"keep"}},
		{toolsbot.OpPDFPages, pdf, []string{"drop"}},
		{toolsbot.OpPDFMerge, two, []string{"merge"}},
		{toolsbot.OpFileInfo, pdf, []string{"info"}},
		{toolsbot.OpFileClean, pdf, []string{"clean"}},
	}
	for _, tt := range tests {
		t.Run(string(tt.off)+" "+strings.Join(tt.codes, " "), func(t *testing.T) {
			e := newEnv(t, slices.DeleteFunc(everythingOn(), func(op toolsbot.Operation) bool { return op == tt.off })...)
			tt.send(e)

			for _, code := range tt.codes {
				menu := e.live()
				data := menu.buttons[len(menu.buttons)-1].CallbackData // any live one has the token
				menu.buttons = []models.InlineKeyboardButton{{Text: code, CallbackData: "t:" + code + data[strings.LastIndex(data, ":"):]}}
				e.send(e.press(menu, code))
			}

			require.Empty(t, e.files.all(), "nothing is downloaded")
			for _, m := range e.messages() {
				require.Empty(t, m.name, "no result")
			}
			freeSlot(t, e)
		})
	}
}
