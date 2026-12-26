package telegram_test

import (
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/toolsbot"
)

const (
	toFiles    = "В Most Files"
	deadToast  = "Эта кнопка не работает. Список команд — в /help"
	filesBot   = "most_files_dev_bot"
	forTheTask = "Привет! Я Most Tools. Вот чем могу помочь:\n"
)

// withFiles is the bot with a way to Most Files.
func withFiles(t *testing.T, ops ...toolsbot.Operation) *env {
	t.Helper()
	e := newEnv(t, ops...)
	e.filesBot = filesBot
	e.restart()
	return e
}

// A link greets for its task and names what of it is allowed; with nothing allowed, and
// for any payload the bot does not know, there is the ordinary greeting.
func TestStart_link(t *testing.T) {
	const ordinary = greetingOn
	long := strings.Repeat("a", 5000)
	tests := []struct {
		name, payload string
		ops           []toolsbot.Operation
		want          string
		with, without []string
		task          string // in the log, "" for no record
	}{
		{name: "photos", payload: "files_photo", ops: everythingOn(), want: forTheTask, task: "photo",
			with: []string{"Собрать PDF", "Сжать картинку", "Перевести WEBP", "Пришли фото или картинку файлом в этот чат"}, without: []string{"Склеить", "метаданные"}},
		{name: "PDFs", payload: "files_pdf", ops: everythingOn(), want: forTheTask, task: "pdf",
			with: []string{"Повернуть", "нужные страницы", "Склеить", "Пришли PDF в этот чат"}, without: []string{"Сжать", "метаданные"}},
		{name: "metadata", payload: "files_meta", ops: everythingOn(), want: forTheTask, task: "meta",
			with: []string{"какие метаданные нашёл", "без метаданных", "PDF или файл Office в этот чат"}, without: []string{"Склеить", "Сжать"}},
		{name: "a part of the task", payload: "files_photo", ops: []toolsbot.Operation{toolsbot.OpCompress, toolsbot.OpPDFMerge}, want: forTheTask, task: "photo",
			with: []string{"Сжать"}, without: []string{"Собрать", "Перевести", "Склеить"}},
		{name: "nothing of the task", payload: "files_pdf", ops: photosOn(), want: ordinary, task: "pdf"},
		{name: "nothing at all", payload: "files_meta", want: greeting + " Меня создают", task: "meta"},
		{name: "no payload", ops: everythingOn(), want: ordinary},
		{name: "unknown", payload: "promo_42", ops: everythingOn(), want: ordinary},
		{name: "the payload of the other bot", payload: "tools_save", ops: everythingOn(), want: ordinary},
		{name: "in capitals", payload: "FILES_PDF", ops: everythingOn(), want: ordinary},
		{name: "with more after it", payload: "files_pdf secret", ops: everythingOn(), want: ordinary},
		{name: "a longer one", payload: "files_pdf_secret", ops: everythingOn(), want: ordinary},
		{name: "typed by hand", payload: "secret текст 👋", ops: everythingOn(), want: ordinary},
		{name: "oversized", payload: "secret" + long, ops: everythingOn(), want: ordinary},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, tt.ops...)

			for range 2 { // a repeated start is answered the same
				e.send(text("/start " + tt.payload))
			}

			got := e.messages()
			require.Len(t, got, 2)
			require.Equal(t, got[0].text, got[1].text)
			require.True(t, strings.HasPrefix(got[0].text, tt.want), got[0].text)
			for _, s := range tt.with {
				require.Contains(t, got[0].text, s)
			}
			for _, s := range tt.without {
				require.NotContains(t, got[0].text, s)
			}
			require.Empty(t, got[0].buttons)

			records := e.logged("started from another bot")
			if tt.task == "" {
				require.Empty(t, records)
			} else {
				require.Len(t, records, 2)
				require.Equal(t, map[string]any{"source": "files", "task": tt.task, "offered": tt.want == forTheTask}, records[0])
			}
			for _, s := range []string{"secret", "promo_42", long, "files_", strconv.FormatInt(userTg, 10)} {
				require.NotContains(t, e.logs.String(), s, "the payload is not logged as a text, nor is the user")
			}
		})
	}
}

// The first result after a link is marked in the log, once and for an hour.
func TestStart_firstResult(t *testing.T) {
	const mark = "first_after_start_from"
	tests := []struct {
		name string
		run  func(e *env)
		want []any // the mark of each finished operation
	}{
		{"marked once", func(e *env) {
			e.send(text("/start files_photo"))
			e.convert()
			e.convert()
		}, []any{"files", nil}},
		{"a failure does not take it", func(e *env) {
			e.send(text("/start files_photo"))
			e.send(e.file(9, "a.jpg", "image/jpeg", []byte("broken"), 0))
			e.tap("PDF")
			e.send(text("/cancel"))
			e.convert()
		}, []any{nil, "files"}},
		{"no link", func(e *env) {
			e.send(text("/start"))
			e.convert()
		}, []any{nil}},
		{"a task that is off", func(e *env) {
			e.send(text("/start files_pdf"))
			e.convert()
		}, []any{nil}},
		{"another start does not take it", func(e *env) {
			e.send(text("/start files_photo"))
			e.send(text("/start"))
			e.convert()
		}, []any{"files"}},
		{"too late", func(e *env) {
			e.send(text("/start files_photo"))
			time.Sleep(time.Hour + time.Second)
			e.convert()
		}, []any{nil}},
		{"a repeated start counts from the last one", func(e *env) {
			e.send(text("/start files_photo"))
			time.Sleep(50 * time.Minute)
			e.send(text("/start files_photo"))
			time.Sleep(50 * time.Minute)
			e.convert()
		}, []any{"files"}},
		{"after a restart", func(e *env) {
			e.send(text("/start files_photo"))
			e.restart()
			e.convert()
		}, []any{nil}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newEnv(t, photosOn()...)

				tt.run(e)

				var got []any
				for _, rec := range e.logged("file operation finished") {
					got = append(got, rec[mark])
				}
				require.Equal(t, tt.want, got)
				require.NotContains(t, e.logs.String(), strconv.FormatInt(userTg, 10))
			})
		})
	}
}

// convert makes a PDF of a new photo.
func (e *env) convert() {
	e.t.Helper()
	e.send(e.picture(100+len(e.messages()), 20, 40))
	e.send(e.press(e.last(), "PDF"))
}

// message is what the user sees now of the message m.
func (e *env) message(m posted) posted {
	e.t.Helper()
	for _, now := range e.messages() {
		if now.id == m.id {
			return now
		}
	}
	e.t.Fatal("no such message")
	panic("unreachable")
}

// The way to Most Files is under every file the bot makes and nowhere else.
func TestToFiles_where(t *testing.T) {
	pdf := func(e *env) *models.Update { return e.pdf(1, 100, 110, 120) }
	image := func(e *env) *models.Update { return e.file(1, "a.jpg", "image/jpeg", testJPEG(e.t, 20, 40), 0) }
	tests := []struct {
		name string
		file func(*env) *models.Update
		taps []string
		text string // answers the question
		want []string
	}{
		{"a converted photo", image, []string{"PDF"}, "", []string{"Ещё раз", toFiles}},
		{"a rotated PDF", pdf, []string{"Повернуть", "90°"}, "", []string{"Ещё раз", toFiles}},
		{"chosen pages", pdf, []string{keep}, "1", []string{"Ещё раз", toFiles}},
		{"the screen of metadata", pdf, []string{info}, "", nil},
	}
	for _, tt := range tests {
		for _, configured := range []bool{true, false} {
			t.Run(tt.name+", configured: "+strconv.FormatBool(configured), func(t *testing.T) {
				e := newEnv(t, everythingOn()...)
				if configured {
					e = withFiles(t, everythingOn()...)
				}
				e.send(tt.file(e))
				for _, label := range tt.taps {
					e.tap(label)
				}
				if tt.text != "" {
					e.send(text(tt.text))
				}
				require.Equal(t, []string{"done"}, e.outcomes())

				var with []string
				for _, m := range e.messages() {
					if strings.Contains(strings.Join(labels(m), " "), toFiles) {
						with = labels(m)
						require.NotEmpty(t, m.name, "only under a file")
					}
				}
				if !configured {
					require.Empty(t, with)
					return
				}
				require.Equal(t, tt.want, with)
			})
		}
	}
}

func TestToFiles_notUnderFailure(t *testing.T) {
	e := withFiles(t, everythingOn()...)
	e.send(e.file(1, "a.jpg", "image/jpeg", []byte("broken"), 0))
	e.tap("PDF")
	require.Equal(t, []string{"unsupported"}, e.outcomes())
	for _, m := range e.messages() {
		require.NotContains(t, labels(m), toFiles)
	}
}

func (e *env) requireWayToFiles(m posted) {
	e.t.Helper()
	sent := len(e.messages())
	e.send(e.press(m, toFiles))
	require.Empty(e.t, e.toast(), "the tap is answered without a toast")
	require.Len(e.t, e.messages(), sent+1)
	answer := e.last()
	for _, s := range []string{"отдельный бот", "Сам я ему ничего не передаю", "Перешли туда файл", "скачай его и пришли"} {
		require.Contains(e.t, answer.text, s)
	}
	require.Len(e.t, answer.buttons, 1)
	require.Equal(e.t, "https://t.me/most_files_dev_bot?start=tools_save", answer.buttons[0].URL)
}

// Whatever becomes of the draft, the file keeps its way to Most Files; only «Ещё раз»
// comes and goes.
func TestToFiles_outlivesTheDraft(t *testing.T) {
	both, one := []string{"Ещё раз", toFiles}, []string{toFiles}
	tests := []struct {
		name string
		then func(e *env, res posted)
		want []string // under the file after that
	}{
		{"nothing happens", func(*env, posted) {}, both},
		{"tapped", func(e *env, res posted) { e.requireWayToFiles(res) }, both},
		{"the draft expired", func(*env, posted) { time.Sleep(16 * time.Minute) }, both},
		{"a restart", func(e *env, _ posted) { e.restart() }, both},
		{"the operations are turned off", func(e *env, _ posted) { e.ops = nil; e.restart() }, both},
		{"another file", func(e *env, _ posted) { e.send(e.picture(2, 20, 40)) }, one},
		{"once more", func(e *env, res posted) { e.send(e.press(res, "Ещё раз")) }, one},
		{"/cancel", func(e *env, _ posted) { e.send(text("/cancel")) }, one},
		{"another result", func(e *env, _ posted) { e.convert() }, one},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := withFiles(t, photosOn()...)
				e.send(e.picture(1, 20, 40))
				e.tap("PDF")
				res := e.result()
				require.Equal(t, both, labels(res))

				tt.then(e, res)

				require.Equal(t, tt.want, labels(e.message(res)))
				e.requireWayToFiles(res)
			})
		})
	}
}

// «Ещё раз» does what it did, next to the other button.
func TestToFiles_againStillWorks(t *testing.T) {
	e := withFiles(t, photosOn()...)
	e.send(e.picture(1, 20, 40))
	e.tap("PDF")
	res := e.result()
	e.requireWayToFiles(res)

	e.send(e.press(res, "Ещё раз"))
	require.Equal(t, []string{"PDF", "Отмена"}, labels(e.last()))
	e.send(e.press(e.last(), "PDF"))
	require.Equal(t, []string{"done", "done"}, e.outcomes())
	require.Equal(t, []string{"Ещё раз", toFiles}, labels(e.result()))
	require.Equal(t, []map[string]any{{"target": "files"}}, e.logged("way to another bot asked"), "one record for one tap, nothing of the user")
}

// Another photo takes the place of the draft during the operation: there is nothing to
// repeat, but the file can be kept.
func TestToFiles_draftReplacedMeanwhile(t *testing.T) {
	for name, method := range map[string]string{"before the file is sent": "editMessageText", "while it is being sent": "sendDocument"} {
		t.Run(name, func(t *testing.T) {
			e := withFiles(t, photosOn()...)
			e.send(e.picture(1, 20, 40))
			menu, more := e.live(), e.picture(2, 40, 20)
			var once sync.Once
			e.api.on[method] = func(*http.Request) { once.Do(func() { e.send(more) }) }

			e.send(e.press(menu, "PDF"))

			require.Equal(t, []string{"done"}, e.outcomes())
			require.Equal(t, []string{toFiles}, labels(e.result()))
			e.requireWayToFiles(e.result())
		})
	}
}

func TestToFiles_notConfiguredAnyMore(t *testing.T) {
	e := withFiles(t, photosOn()...)
	e.send(e.picture(1, 20, 40))
	e.tap("PDF")
	res := e.result()
	e.filesBot = ""
	e.restart()
	sent := len(e.messages())

	e.send(e.press(res, toFiles))

	require.Equal(t, deadToast, e.toast())
	require.Len(t, e.messages(), sent)
	require.Empty(t, e.logged("way to another bot asked"))
}
