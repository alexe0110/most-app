package telegram_test

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

const (
	keep = "Оставить страницы"
	drop = "Убрать страницы"
)

// asked is the bot at the question about the pages of a PDF with a page per width.
func asked(t *testing.T, e *env, label string, widths ...int) {
	t.Helper()
	e.send(e.pdf(1, widths...))
	e.tap(label)
	require.Contains(t, e.live().text, "Например: ")
}

func TestPages_chosen(t *testing.T) {
	five := []int{100, 110, 120, 130, 140}
	tests := []struct {
		name, label, answer string
		widths              []int
		want                []int
	}{
		{"one", keep, "2", five, []int{110}},
		{"a range and a page", keep, "1-3, 5", five, []int{100, 110, 120, 140}},
		{"in the order of the file", keep, "5,1", five, []int{100, 140}},
		{"all of them", keep, "1-5", five, five},
		{"repeated", keep, "2, 2, 1-2", five, []int{100, 110}},
		{"one removed", drop, "2", five, []int{100, 120, 130, 140}},
		{"all but one removed", drop, "1-4", five, []int{140}},
		{"spaces and line breaks around", keep, " 2 - 3 ,\u00a0005\n", five, []int{110, 120, 140}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, pdfsOn()...)
			asked(t, e, tt.label, tt.widths...)
			require.Contains(t, e.live().text, "В этом PDF 5\u00a0страниц.")
			question := e.live()

			e.send(text(tt.answer))

			widths, _ := pagesOf(t, e.result().data)
			require.Equal(t, tt.want, widths)
			require.Equal(t, "Файл 1-изменён.pdf", e.result().name)
			require.Equal(t, []string{"done"}, e.outcomes(), "counting is a step of the operation, not one more")
			require.Equal(t, []string{again}, labels(e.live()))
			require.Equal(t, question.text, e.messages()[0].text, "the question answered stays")
		})
	}
}

// A selection that does not fit is refused without a download, with the number of pages,
// and the question stays.
func TestPages_refused(t *testing.T) {
	const wrong = "Такие страницы не подходят: в PDF 3\u00a0страницы."
	tests := []struct{ name, label, answer, want string }{
		{"words", keep, "первую", wrong},
		{"an empty part", keep, "1,,2", wrong},
		{"spaces only", keep, " ", wrong},
		{"reversed", keep, "3-1", wrong},
		{"out of range", keep, "2-4", wrong},
		{"zero", drop, "0", wrong},
		{"an unknown command", keep, "/pages", wrong},
		{"everything removed", drop, "1-3", "Так в PDF не останется ни одной страницы."},
		{"full-width digits", keep, "\uff11", wrong},
		{"a typographic dash", keep, "1\u20132", wrong},
		{"an emoji", keep, "1\ufe0f\u20e3", wrong},
		{"a control character", keep, "1\x00", wrong},
		{"HTML", keep, "<b>1</b>", wrong},
		{"negative", drop, "-1", wrong},
		{"a number over int", keep, "99999999999999999999", wrong},
		{"a huge range", keep, "1-999999", wrong},
		{"a very long answer", keep, strings.Repeat("1,", 2047) + "x", wrong},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, pdfsOn()...)
			asked(t, e, tt.label, 100, 110, 120)

			e.send(text(tt.answer))

			require.True(t, strings.HasPrefix(e.live().text, tt.want), e.live().text)
			require.Contains(t, e.live().text, "Например: 1, 3.")
			require.Equal(t, []string{"Назад", "Отмена"}, labels(e.live()))
			require.Len(t, e.files.all(), 1, "only the count")
			require.Empty(t, e.outcomes())

			e.send(text("2"))
			require.Equal(t, []string{"done"}, e.outcomes())
		})
	}
}

// The way back, another question about the same file, and the pages are counted once.
func TestPages_back(t *testing.T) {
	e := newEnv(t, pdfsOn()...)
	asked(t, e, keep, 100, 110)
	old := e.live()
	e.tap("Назад")
	require.Equal(t, []string{"Повернуть", keep, drop, "Отмена"}, labels(e.live()))
	e.send(text("1"))
	require.True(t, strings.HasPrefix(e.last().text, unknownOn), "nothing is asked any more")

	e.tap(drop)
	require.Contains(t, e.live().text, "<b>Какие страницы убрать?</b>\nНапиши номера. Например: 2.")
	require.Len(t, e.files.all(), 1)
	e.send(e.press(old, "Назад"))
	require.Equal(t, "Кнопка устарела. Нажми кнопку в последнем сообщении", e.toast())

	e.send(text("1"))
	widths, _ := pagesOf(t, e.result().data)
	require.Equal(t, []int{110}, widths)
}

func TestPages_onlyOne(t *testing.T) {
	const onePage = "В этом PDF одна страница, выбирать не из чего."
	pagesAndMerge := []toolsbot.Operation{toolsbot.OpPDFPages, toolsbot.OpPDFMerge}
	tests := []struct {
		name   string
		ops    []toolsbot.Operation
		failed bool // an attempt to count them before
		want   string
		menu   []string // nil: no buttons
	}{
		{"other actions are left", pdfsOn(), false, onePage + "\n\n📄 <b>Что сделать с PDF?</b>\nPDF · 1\u00a0стр.", []string{"Повернуть", "Отмена"}},
		{"it can still be merged", pagesAndMerge, false, onePage + "\n\n📄 <b>Пришли ещё PDF</b>", []string{"Отмена"}},
		{"another PDF would not join it", pagesAndMerge, true, onePage + " Пришли PDF, где страниц больше.", nil},
		{"nothing is left", []toolsbot.Operation{toolsbot.OpPDFPages}, false, onePage + " Пришли PDF, где страниц больше.", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, tt.ops...)
			e.send(e.pdf(1, 100))
			if tt.failed {
				e.files.err = errors.New("down")
				e.tap(keep)
				e.files.err = nil
			}
			e.tap(keep)

			require.True(t, strings.HasPrefix(e.last().text, tt.want), e.last().text)
			require.ElementsMatch(t, tt.menu, labels(e.last()))
			if tt.menu == nil {
				e.send(text("/cancel"))
				require.True(t, strings.HasPrefix(e.last().text, cancelled), "nothing is waiting")
			}

			e.send(e.pdf(2, 100, 110))
			require.NotEmpty(t, e.live().buttons)
		})
	}
}

// What ends a question without an answer: the text after it is just a text.
func TestQuestion_abandoned(t *testing.T) {
	questions := []struct {
		name      string
		ask       func(t *testing.T, e *env)
		answer    string
		downloads int // before the answer
	}{
		{"pages", func(t *testing.T, e *env) { asked(t, e, keep, 100, 110) }, "1", 1},
		{"size", func(t *testing.T, e *env) { askedSize(t, e, "a.jpg") }, "300", 0},
	}
	tests := []struct {
		name string
		end  func(*env)
	}{
		{"/cancel", func(e *env) { e.send(text("/cancel")) }},
		{"the button", func(e *env) { e.tap("Отмена") }},
		{"one more file", func(e *env) { e.send(e.pdf(2, 100)) }},
		{"another kind of file", func(e *env) { e.send(e.picture(2, 20, 40)) }},
		{"back", func(e *env) { e.tap("Назад") }},
		{"it expired", func(*env) { time.Sleep(15*time.Minute + time.Second) }},
		{"a restart", func(e *env) { e.restart() }},
	}
	for _, q := range questions {
		for _, tt := range tests {
			t.Run(q.name+"/"+tt.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					e := newEnv(t, everythingOn()...)
					q.ask(t, e)
					question := e.live()

					tt.end(e)
					e.send(text(q.answer))

					require.True(t, strings.HasPrefix(e.last().text, unknownOn), e.last().text)
					require.Len(t, e.files.all(), q.downloads)
					require.Empty(t, e.outcomes())
					e.send(e.press(posted{id: question.id, buttons: question.buttons}, "Назад"))
					require.Contains(t, []string{gone, moved}, e.toast())
					e.send(text("/cancel"))
				})
			})
		}
	}
}

// Commands are answered in the middle of the question, which waits on.
func TestPages_commandMeanwhile(t *testing.T) {
	e := newEnv(t, pdfsOn()...)
	asked(t, e, keep, 100, 110)
	e.send(text("/help"))
	require.True(t, strings.HasPrefix(e.last().text, helpOn))
	e.send(text("2"))
	require.Equal(t, []string{"done"}, e.outcomes())
}

func TestPages_endedWhileCounting(t *testing.T) {
	tests := []struct {
		name    string
		end     func(e *env, letGo func())
		want    string // what the message about the count says
		outcome []string
	}{
		{"canceled", func(e *env, _ func()) { e.send(text("/cancel")) }, "Остановил обработку.", []string{"canceled"}},
		{"replaced", func(e *env, letGo func()) { e.send(e.picture(2, 20, 40)); letGo() }, "Про страницы уже не спрашиваю", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newEnv(t, everythingOn()...)
				e.send(e.pdf(1, 100, 110))
				letGo := blocked(t, e, keep)
				require.Contains(t, e.live().text, "Считаю страницы.")

				tt.end(e, letGo)
				synctest.Wait()

				require.True(t, strings.HasPrefix(e.messages()[0].text, tt.want), e.messages()[0].text)
				require.Equal(t, tt.outcome, e.outcomes())
				e.send(text("/cancel"))
			})
		})
	}
}

// Two answers at once run one operation.
func TestPages_answeredTwice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, pdfsOn()...)
		asked(t, e, keep, 100, 110)
		free := make(chan struct{})
		e.files.block = func(context.Context) error { <-free; return nil }
		go e.send(text("1"))
		synctest.Wait()

		e.send(text("1"))
		require.True(t, strings.HasPrefix(e.last().text, unknownOn), e.last().text)

		close(free)
		synctest.Wait()
		require.Equal(t, []string{"done"}, e.outcomes())
	})
}

// An operation on an older draft is running: the answer is not lost to it.
func TestPages_userBusy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, pdfsOn()...)
		asked(t, e, keep, 100, 110)
		_, release, err := e.media.Acquire(t.Context(), strconv.FormatInt(userTg, 10), admission.Single)
		require.NoError(t, err)

		e.send(text("1"))

		require.Contains(t, e.live().text, "Ещё не закончил прошлую обработку.")
		require.Equal(t, []string{"busy"}, e.outcomes())
		release()
	})
}

// The count is made once for a file and goes with it.
func TestPages_countKeptWithFile(t *testing.T) {
	e := newEnv(t, pdfsOn()...)
	asked(t, e, keep, 100, 110)
	e.send(text("1"))
	e.tap(again)

	e.tap(drop)

	require.Contains(t, e.live().text, "В этом PDF 2\u00a0страницы.")
	require.Len(t, e.files.all(), 2, "the count and the first operation")

	e.send(e.pdf(2, 100, 110, 120))
	e.tap(keep)
	require.Contains(t, e.live().text, "В этом PDF 3\u00a0страницы.")
	require.Equal(t, []string{"file-id-1", "file-id-1", "file-id-2"}, e.files.all(), "a new file is counted anew")
}

// While the bot waits for the answer it holds neither the slot nor the run of the user.
func TestPages_noSlotWhileAsking(t *testing.T) {
	e := newEnv(t, pdfsOn()...)
	asked(t, e, keep, 100, 110)

	freeSlot(t, e)
}

func TestPages_limit(t *testing.T) {
	t.Run("500 pages", func(t *testing.T) {
		e := newEnv(t, pdfsOn()...)
		asked(t, e, keep, make([]int, 500)...)
		require.Contains(t, e.live().text, "В этом PDF 500\u00a0страниц.")

		e.send(text("500"))

		require.Equal(t, []string{"done"}, e.outcomes())
	})
	t.Run("501 pages", func(t *testing.T) {
		e := newEnv(t, pdfsOn()...)
		e.send(e.pdf(1, make([]int, 501)...))

		e.tap(keep)

		require.Contains(t, e.live().text, "В PDF слишком много страниц: обрабатываю до 500\u00a0страниц.")
		require.Equal(t, []string{"too_many_pages"}, e.outcomes())
		e.send(text("1"))
		require.True(t, strings.HasPrefix(e.last().text, unknownOn), "nothing is asked")
	})
}
