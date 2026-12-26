package telegram_test

import (
	"bytes"
	"context"
	"errors"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-telegram/bot/models"
	pdfapi "github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

// drawnPicture matches a picture placed on a PDF page: its width and height.
var drawnPicture = regexp.MustCompile(`q (\S+) 0 0 (\S+) \S+ \S+ cm /I\S+ Do Q`)

// pageAspects is the width-to-height ratio of the picture on each page.
func pageAspects(t *testing.T, pdf []byte) []float64 {
	t.Helper()
	conf := model.NewStatelessConfiguration()
	doc, err := pdfapi.ReadValidateAndOptimize(t.Context(), bytes.NewReader(pdf), conf, nil)
	require.NoError(t, err)
	out := make([]float64, doc.PageCount)
	for i := range out {
		r, err := pdfcpu.ExtractPageContent(t.Context(), doc, i+1)
		require.NoError(t, err)
		content, err := io.ReadAll(r)
		require.NoError(t, err)
		drawn := drawnPicture.FindSubmatch(content)
		require.Len(t, drawn, 3, "page %d", i+1)
		w, err := strconv.ParseFloat(string(drawn[1]), 64)
		require.NoError(t, err)
		h, err := strconv.ParseFloat(string(drawn[2]), 64)
		require.NoError(t, err)
		out[i] = w / h
	}
	return out
}

func TestResult_pdf(t *testing.T) {
	e := newEnv(t, allOn()...)
	e.send(e.picture(3, 60, 20))
	e.send(e.picture(1, 20, 40))
	e.send(e.picture(2, 40, 40))
	e.tap("Собрать PDF")

	res := e.result()
	require.InDeltaSlice(t, []float64{0.5, 1, 3}, pageAspects(t, res.data), 0.01)
	require.Regexp(t, `^Скан \d\d\.\d\d\.\d{4}\.pdf$`, res.name)
	require.Regexp(t, `^Готово: 3\x{a0}страницы, \d+\x{a0}КБ$`, res.text)
	require.Equal(t, res.id, e.live().id, "the result has the only live button")
	require.Equal(t, []string{"Ещё раз"}, labels(res))
	require.Equal(t, []string{"done"}, e.outcomes())
}

func TestResult_image(t *testing.T) {
	webp, err := os.ReadFile("../../platform/convert/testdata/tiny.webp")
	require.NoError(t, err)
	large := testJPEG(t, 1600, 1000)
	require.Greater(t, len(large), mb)
	tests := []struct {
		name, file, mime string
		data             []byte
		button           string
		wantName         string
		wantText         string
		limit            int
	}{
		{"compressed", "Чек.jpg", "image/jpeg", large, "Сжать до 1\u00a0МБ", "Чек-сжатый.jpg", `^Готово: .*\x{a0}[КМ]Б \(было \d,\d\x{a0}МБ\)$`, mb},
		{"to JPG", "cat.webp", "image/webp", webp, "В JPG", "cat-JPG.jpg", `^Готово: \d+\x{a0}КБ \(было 1\x{a0}КБ\)$`, mb},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, allOn()...)
			e.send(e.file(1, tt.file, tt.mime, tt.data, len(tt.data)))
			e.tap(tt.button)

			res := e.result()
			require.Equal(t, tt.wantName, res.name)
			require.Regexp(t, tt.wantText, res.text)
			require.LessOrEqual(t, len(res.data), tt.limit)
			_, err := jpeg.DecodeConfig(bytes.NewReader(res.data))
			require.NoError(t, err)
		})
	}
}

// The same files again: another choice, and more pages.
func TestAgain(t *testing.T) {
	e := newEnv(t, allOn()...)
	e.send(e.picture(1, 20, 40))
	e.tap("PDF")
	first := e.result()
	e.tap("Ещё раз")
	require.Equal(t, []string{"PDF", "Отмена"}, labels(e.live()))
	e.send(e.press(first, "Ещё раз"))
	require.Equal(t, "Кнопка устарела. Нажми кнопку в последнем сообщении", e.toast(), "a double tap opens it once")

	e.send(e.picture(2, 40, 20))
	e.tap("Собрать PDF")
	require.Len(t, pageAspects(t, e.result().data), 2)

	e.send(e.picture(3, 20, 20))
	require.Contains(t, e.live().text, "Что сделать с картинкой?", "after a result a photo starts anew")
}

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
			func(e *env) { e.files.data["file-id-2"] = e.files.data["file-id-1"] }, "Фото вместе больше 20\u00a0МБ", "too_large"},
		{"refused by Telegram", func(_ *testing.T, e *env) { e.api.answers["sendDocument"] = refused }, func(e *env) { delete(e.api.answers, "sendDocument") },
			"Файл сделал, но не отправил", "not_sent"},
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
				e := newEnv(t, allOn()...)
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
	e := newEnv(t, allOn()...)
	e.send(e.picture(1, 20, 40))
	e.api.answers["sendDocument"] = `{"ok":false,"error_code":502,"description":"Bad Gateway"}`
	e.tap("PDF")

	require.Equal(t, "Не знаю, дошёл ли файл: ответа от Telegram нет. Проверь чат. Если файла нет, нажми «Ещё раз».", e.live().text)
	require.Equal(t, []string{"delivery_unknown"}, e.outcomes())

	delete(e.api.answers, "sendDocument")
	e.tap("Ещё раз")
	e.tap("PDF")
	require.Equal(t, []string{"delivery_unknown", "done"}, e.outcomes())
}

// blocked starts an operation that waits in its download until it is canceled or
// let go.
func blocked(t *testing.T, e *env, label string) (letGo func()) {
	t.Helper()
	free := make(chan struct{})
	e.files.block = func(ctx context.Context) error {
		select {
		case <-free:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	tapped := e.press(e.live(), label)
	go e.send(tapped)
	synctest.Wait()
	return func() { close(free); synctest.Wait() }
}

func TestDuplicateTap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, allOn()...)
		e.send(e.picture(1, 20, 40))
		tapped := e.press(e.live(), "PDF")
		letGo := blocked(t, e, "PDF")

		e.send(tapped)
		require.Equal(t, "Уже обрабатываю. Остановить — /cancel", e.toast())
		e.send(text("/help"))
		require.Contains(t, e.last().text, helpOn, "commands are answered meanwhile")

		letGo()
		require.Equal(t, []string{"done"}, e.outcomes())
		require.Len(t, e.files.all(), 1)
	})
}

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
				e := newEnv(t, allOn()...)
				e.send(e.picture(1, 20, 40))
				menu := e.live()
				if tt.running {
					blocked(t, e, "PDF")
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
				e.send(e.press(menu, "PDF"))
				require.Equal(t, "Этот файл я уже не помню. Пришли его ещё раз", e.toast())

				// The slot is free: another file is processed at once.
				e.files.block = nil
				e.send(e.picture(2, 20, 40))
				e.tap("PDF")
				require.NotEmpty(t, e.result().data)
			})
		})
	}
}

// stuck is a converter that works until it is canceled.
type stuck struct{ toolsbot.Converter }

func (stuck) PhotosToPDF(ctx context.Context, _ [][]byte) (toolsbot.File, error) {
	<-ctx.Done()
	return toolsbot.File{}, ctx.Err()
}

// An operation ends before its handler has to, so the user still gets the outcome.
func TestOperation_outOfTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, allOn()...)
		e.conv = stuck{}
		e.restart()
		e.send(e.picture(1, 20, 40))

		e.tap("PDF")

		require.Contains(t, e.live().text, "Не успел: обработка заняла слишком много времени")
		require.Equal(t, []string{"PDF", "Отмена"}, labels(e.live()))
		require.Equal(t, []string{"timeout"}, e.outcomes())
	})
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
				e := newEnv(t, allOn()...)
				undo := tt.setup(t, e)
				e.send(e.picture(1, 20, 40))
				go e.send(e.press(e.last(), "PDF"))
				synctest.Wait()

				e.send(text("/cancel"))
				synctest.Wait()

				require.Equal(t, []string{"canceled"}, e.outcomes())
				for _, m := range e.messages() {
					require.Empty(t, m.name, "no result")
				}
				undo()
				e.send(e.picture(2, 20, 40))
				e.tap("PDF")
				require.Equal(t, []string{"canceled", "done"}, e.outcomes(), "the slot is free")
			})
		})
	}
}

// Whatever becomes of the bot's messages, the file is sent once and the slot is
// freed.
func TestResult_messagesFail(t *testing.T) {
	const (
		notModified = `{"ok":false,"error_code":400,"description":"Bad Request: message is not modified"}`
		cantEdit    = `{"ok":false,"error_code":400,"description":"Bad Request: message can't be edited"}`
		blockedBot  = `{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`
	)
	tests := []struct {
		name    string
		answers map[string]string
		sent    int // messages of the bot after the menu
		outcome string
	}{
		{"not modified", map[string]string{"editMessageText": notModified}, 1, "done"},
		{"the menu can't be edited", map[string]string{"editMessageText": cantEdit}, 2, "done"},
		{"no toast for the tap", map[string]string{"answerCallbackQuery": cantEdit}, 1, "done"},
		{"blocked", map[string]string{"editMessageText": blockedBot, "sendDocument": blockedBot, "sendMessage": blockedBot}, 0, "not_sent"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, allOn()...)
			e.send(e.picture(1, 20, 40))
			menu := e.last()
			e.api.answers = tt.answers

			e.send(e.press(menu, "PDF"))

			require.Equal(t, []string{tt.outcome}, e.outcomes())
			require.Len(t, e.messages(), 1+tt.sent)
			_, release, err := e.media.Acquire(t.Context(), strconv.FormatInt(userTg, 10), admission.Single)
			require.NoError(t, err)
			release()
		})
	}
}

// A cancel that catches the upload cannot tell whether the file has arrived.
func TestCancel_whileSending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, allOn()...)
		e.send(e.picture(1, 20, 40))
		e.api.on["sendDocument"] = func(r *http.Request) { <-r.Context().Done() }
		go e.send(e.press(e.live(), "PDF"))
		synctest.Wait()

		e.send(text("/cancel"))
		synctest.Wait()

		require.Equal(t, "Не знаю, дошёл ли файл: ответа от Telegram нет. Проверь чат. Если файла нет, пришли фото ещё раз.", e.messages()[0].text)
		require.Equal(t, []string{"delivery_unknown"}, e.outcomes())
	})
}

// A photo sent during an operation starts a new draft, and one operation of a
// user does not wait for another.
func TestNewDraft_whileRunning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, allOn()...)
		e.send(e.picture(1, 20, 40))
		letGo := blocked(t, e, "PDF")

		e.send(e.picture(2, 40, 20))
		menu := e.last()
		require.Equal(t, []string{"PDF", "Отмена"}, labels(menu))
		e.send(e.press(menu, "PDF"))
		require.Equal(t, "Уже обрабатываю. Остановить — /cancel", e.toast())

		letGo()
		require.Empty(t, e.result().buttons, "the draft of the result is gone")
		require.Equal(t, menu.id, e.live().id)
		e.tap("PDF")
		require.InDeltaSlice(t, []float64{2}, pageAspects(t, e.result().data), 0.01)
	})
}

func TestBusy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, allOn()...)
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

func TestDraft_expires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, allOn()...)
		e.send(e.picture(1, 20, 40))
		time.Sleep(15*time.Minute + time.Second)
		e.tap("PDF")
		require.Equal(t, "Этот файл я уже не помню. Пришли его ещё раз", e.toast())
		require.Empty(t, e.files.all())
	})
}

func TestDeadButton_operationsOn(t *testing.T) {
	for _, data := range []string{"st:p:1", "t:", "t:rotate:x", "t:c3:x"} {
		t.Run(data, func(t *testing.T) {
			e := newEnv(t, allOn()...)
			u := pressed(models.ChatTypePrivate)
			u.CallbackQuery.Data = data
			e.send(u)
			require.Equal(t, []call{{"answerCallbackQuery", "", "Эта кнопка не работает. Список команд — в /help"}}, e.api.all())
		})
	}
}

// However an operation fails, its log line names neither the user nor the file.
func TestLogsNameNobody_operation(t *testing.T) {
	tests := []struct {
		name, method, answer string
		ownDownload          bool // through the bot's getFile
		outcome              string
	}{
		{name: "done", outcome: "done"},
		{name: "getFile cut short", method: "getFile", ownDownload: true, outcome: "download_failed",
			answer: `{"ok":true,"result":{"file_id":"secret-id","file_path":"photos/secret.jpg"`},
		{name: "getFile refused", method: "getFile", ownDownload: true, outcome: "download_failed",
			answer: `{"ok":false,"error_code":400,"description":"Bad Request: wrong file_id"}`},
		{name: "an upload answer cut short", method: "sendDocument", outcome: "delivery_unknown",
			answer: `{"ok":true,"result":{"chat":{"id":700100200300,"username":"secret"},"document":{"file_id":"secret-id"`},
		{name: "an edit answer cut short", method: "editMessageText", outcome: "done",
			answer: `{"ok":true,"result":{"chat":{"id":700100200300,"username":"secret"},"text":"secret"`},
		{name: "a markup answer cut short", method: "editMessageReplyMarkup", outcome: "done",
			answer: `{"ok":true,"result":{"chat":{"id":700100200300,"username":"secret"},"text":"secret"`},
		{name: "a menu answer cut short", method: "sendMessage", outcome: "",
			answer: `{"ok":true,"result":{"chat":{"id":700100200300,"username":"secret"},"text":"secret"`},
		{name: "blocked", method: "sendDocument", outcome: "not_sent",
			answer: `{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, allOn()...)
			if tt.ownDownload {
				e.download = nil
				e.restart()
			}
			e.api.answers[tt.method] = tt.answer
			e.send(e.file(1, "secret.jpg", "image/jpeg", testJPEG(t, 20, 40), 0))
			if tt.outcome != "" { // otherwise there is no menu to tap
				e.tap("PDF")
				require.Equal(t, []string{tt.outcome}, e.outcomes())
				require.Contains(t, e.logs.String(), `"op":"`+string(toolsbot.OpPhotoPDF)+`"`)
			}
			logs := e.logs.String()
			for _, s := range []string{"secret", "file-id", strconv.FormatInt(userTg, 10), token} {
				require.NotContains(t, logs, s)
			}
		})
	}
}
