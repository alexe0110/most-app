package telegram_test

import (
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/toolsbot"
)

const (
	toFiles    = "Сохранить в Most Files"
	deadToast  = "Эта кнопка не работает. Список команд — в /help"
	filesBot   = "most_files_dev_bot"
	forTheTask = "в этот чат — помогу обработать. Сами файлы сюда не попадают"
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
			with: []string{"Пришли фото или картинку файлом в этот чат", "• Фото в PDF, сжатие и WEBP в JPG\n\n"}, without: []string{"Страницы", "метаданных"}},
		{name: "PDFs", payload: "files_pdf", ops: everythingOn(), want: forTheTask, task: "pdf",
			with: []string{"Пришли PDF в этот чат", "• Страницы и склейка PDF\n\n"}, without: []string{"сжатие", "метаданных"}},
		{name: "metadata", payload: "files_meta", ops: everythingOn(), want: forTheTask, task: "meta",
			with: []string{"Пришли файл в этот чат", "• Просмотр и очистка метаданных\n\n"}, without: []string{"Страницы", "сжатие"}},
		{name: "a part of the task", payload: "files_photo", ops: []toolsbot.Operation{toolsbot.OpCompress, toolsbot.OpPDFMerge}, want: forTheTask, task: "photo",
			with: []string{"• Сжатие фото\n\n"}, without: []string{"в PDF", "WEBP", "Склейка"}},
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
		{name: "photos off, the rest on", payload: "files_photo", ops: append(pdfsOn(), metadataOn()...), want: ordinary, task: "photo"},
		{name: "metadata off, the rest on", payload: "files_meta", ops: append(photosOn(), pdfsOn()...), want: ordinary, task: "meta"},
		{name: "photos, nothing at all", payload: "files_photo", want: greeting + " Меня создают", task: "photo"},
		{name: "PDFs, nothing at all", payload: "files_pdf", want: greeting + " Меня создают", task: "pdf"},
		{name: "a space before", payload: " files_pdf", ops: everythingOn(), want: ordinary},
		{name: "a space after", payload: "files_pdf ", ops: everythingOn(), want: ordinary},
		{name: "a line break after", payload: "files_pdf\nsecret", ops: everythingOn(), want: ordinary},
		{name: "a zero byte after", payload: "files_pdf\x00", ops: everythingOn(), want: ordinary},
		{name: "a right-to-left mark", payload: "\u202efiles_pdf", ops: everythingOn(), want: ordinary},
		{name: "HTML", payload: "<b>secret</b>", ops: everythingOn(), want: ordinary},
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
			require.Contains(t, got[0].text, tt.want)
			require.Equal(t, tt.want == forTheTask, strings.Contains(got[0].text, forTheTask), "only the task has its greeting")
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
			e.tap(toPDF)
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
	e.send(e.press(e.last(), toPDF))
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

// The mark is of the user who has followed the link, not of whoever is done next.
func TestStart_firstResultOfTheSameUser(t *testing.T) {
	const other = int64(700100200301)
	e := newEnv(t, photosOn()...)
	as := func(u *models.Update) *models.Update {
		if u.Message != nil {
			u.Message.From.ID, u.Message.Chat.ID = other, other
		} else {
			u.CallbackQuery.From.ID, u.CallbackQuery.Message.Message.Chat.ID = other, other
		}
		return u
	}
	e.send(text("/start files_photo"))

	e.send(as(e.picture(1, 20, 40)))
	e.send(as(e.press(e.last(), toPDF)))
	e.convert()

	got := e.logged("file operation finished")
	require.Len(t, got, 2)
	require.NotContains(t, got[0], "first_after_start_from")
	require.Equal(t, "files", got[1]["first_after_start_from"])
}
