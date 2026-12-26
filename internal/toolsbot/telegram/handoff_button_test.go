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
)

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
	tests := []struct {
		name, data, answer, outcome string // answer of Telegram to sendDocument
	}{
		{"a broken file", "broken", "", "unsupported"},
		{"Telegram refused the file", "", `{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`, "not_sent"},
		{"no answer to the upload", "", `{"ok":false,"error_code":502,"description":"Bad Gateway"}`, "delivery_unknown"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := withFiles(t, everythingOn()...)
			data := []byte(tt.data)
			if tt.data == "" {
				data = testJPEG(t, 20, 40)
			}
			e.send(e.file(1, "a.jpg", "image/jpeg", data, 0))
			e.api.answers["sendDocument"] = tt.answer

			e.tap("PDF")

			require.Equal(t, []string{tt.outcome}, e.outcomes())
			for _, m := range e.messages() {
				require.NotContains(t, labels(m), toFiles)
			}
		})
	}
}

// The button only explains, so each tap is answered the same, however old the
// message is, and a user who has blocked the bot changes nothing.
func TestToFiles_taps(t *testing.T) {
	const blocked = `{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`
	tests := []struct {
		name string
		then func(e *env, tap *models.Update)
	}{
		{"twice", func(*env, *models.Update) {}},
		{"a message too old to reach", func(_ *env, tap *models.Update) {
			tap.CallbackQuery.Message = models.MaybeInaccessibleMessage{
				Type:                models.MaybeInaccessibleMessageTypeInaccessibleMessage,
				InaccessibleMessage: &models.InaccessibleMessage{Chat: models.Chat{ID: userTg, Type: models.ChatTypePrivate}},
			}
		}},
		{"the bot is blocked", func(e *env, _ *models.Update) { e.api.answers["sendMessage"] = blocked }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := withFiles(t, photosOn()...)
			e.send(e.picture(1, 20, 40))
			e.tap("PDF")
			tap := e.press(e.result(), toFiles)
			tt.then(e, tap)
			before := len(e.api.all())

			e.send(tap)
			e.send(tap)

			var sent []string
			for _, c := range e.api.all()[before:] {
				sent = append(sent, c.method)
			}
			require.Equal(t, []string{"answerCallbackQuery", "sendMessage", "answerCallbackQuery", "sendMessage"}, sent)
			require.Len(t, e.logged("way to another bot asked"), 2)
			require.NotContains(t, e.logs.String(), strconv.FormatInt(userTg, 10))
		})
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
