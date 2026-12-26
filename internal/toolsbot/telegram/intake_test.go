package telegram_test

import (
	"strings"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

const mb = 1 << 20

func TestFile_menu(t *testing.T) {
	const c1, c2, c5 = "Сжать до 1\u00a0МБ", "Сжать до 2\u00a0МБ", "Сжать до 5\u00a0МБ"
	doc := func(name, mime string, size int) func(*env) *models.Update {
		return func(e *env) *models.Update { return e.file(1, name, mime, nil, size) }
	}
	live := func(sizes []models.PhotoSize) func(*env) *models.Update {
		return func(*env) *models.Update {
			return message(func(m *models.Message) { m.LivePhoto = &models.LivePhoto{FileID: "video", Photo: sizes} })
		}
	}
	tests := []struct {
		name   string
		ops    []toolsbot.Operation
		update func(*env) *models.Update
		want   string   // how the answer begins
		menu   []string // nil: no buttons
	}{
		{"a photo", allOn(), func(e *env) *models.Update { return e.picture(1, 20, 40) }, "Что сделать с картинкой? Можно прислать ещё", []string{"PDF", "Отмена"}},
		{"the still of a live photo", allOn(), live([]models.PhotoSize{{FileID: "still", FileSize: 1}}), "Что сделать", []string{"PDF", "Отмена"}},
		{"a live photo without a still", allOn(), live(nil), "Этот файл не взял: обрабатываю только картинки", nil},
		{"a JPG", allOn(), doc("a.jpg", "image/jpeg", 3*mb), "Что сделать", []string{"PDF", c1, c2, "Отмена"}},
		{"a WebP of an unknown size", allOn(), doc("a.webp", "image/webp", 0), "Что сделать", []string{"PDF", "В JPG", c1, c2, c5, "Отмена"}},
		{"compression only", []toolsbot.Operation{toolsbot.OpCompress}, doc("a.png", "image/png", 6*mb), "Что сделать с картинкой?", []string{c1, c2, c5, "Отмена"}},
		{"nothing to do", []toolsbot.Operation{toolsbot.OpCompress}, doc("a.png", "image/png", 10), "С этой картинкой мне сейчас нечего сделать", nil},
		{"at the limit", allOn(), doc("a.png", "image/png", tg.MaxFileBytes), "Что сделать", []string{"PDF", c1, c2, c5, "Отмена"}},
		{"over the limit", allOn(), doc("a.png", "image/png", tg.MaxFileBytes+1), "Этот файл не взял: больше 20\u00a0МБ", nil},
		{"HEIC", allOn(), doc("a.heic", "image/heic", 10), "Этот файл не взял: HEIC, HEIF и AVIF", nil},
		{"HEIC without a type", allOn(), doc("a.HEIC", "", 10), "Этот файл не взял: HEIC, HEIF и AVIF", nil},
		{"a PDF", allOn(), doc("a.pdf", "application/pdf", 10), "Этот файл не взял: обрабатываю только картинки", nil},
		{"a .jpg under a foreign type", allOn(), doc("a.jpg", "application/octet-stream", 10), "Этот файл не взял: обрабатываю только картинки", nil},
		{"a GIF file", allOn(), doc("a.gif", "image/gif", 10), "Этот файл не взял: обрабатываю только картинки", nil},
		{"an animation", allOn(), func(*env) *models.Update {
			return message(func(m *models.Message) {
				m.Animation = &models.Animation{FileID: "gif"}
				m.Document = &models.Document{FileID: "gif", MimeType: "image/png"}
			})
		}, "Голосовые, видео, стикеры", nil},
		{"PDF only, a WebP", []toolsbot.Operation{toolsbot.OpPhotoPDF}, doc("a.webp", "image/webp", 10), "Что сделать", []string{"PDF", "Отмена"}},
		{"to JPG only, a WebP", []toolsbot.Operation{toolsbot.OpWebPJPG}, doc("a.webp", "image/webp", 10), "Что сделать с картинкой?", []string{"В JPG", "Отмена"}},
		{"to JPG only, a JPG", []toolsbot.Operation{toolsbot.OpWebPJPG}, doc("a.jpg", "image/jpeg", 10), "С этой картинкой мне сейчас нечего сделать", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, tt.ops...)

			e.send(tt.update(e))

			require.Len(t, e.api.all(), 1)
			require.Empty(t, e.files.all(), "nothing is downloaded before a choice")
			require.True(t, strings.HasPrefix(e.last().text, tt.want), e.last().text)
			if tt.menu == nil {
				require.Empty(t, e.last().buttons)
				return
			}
			require.Equal(t, tt.menu, labels(e.last()))
		})
	}
}

// Images sent one by one become pages; only the newest message has buttons, and
// a refusal leaves the draft as it was.
func TestFile_addMore(t *testing.T) {
	e := newEnv(t, allOn()...)
	e.send(e.picture(5, 20, 40))
	first := e.live()
	e.send(e.picture(3, 40, 40))
	require.Equal(t, []string{"Собрать PDF", "Отмена"}, labels(e.live()))

	e.send(e.press(first, "PDF"))
	require.Equal(t, "Кнопка устарела. Нажми кнопку в последнем сообщении", e.toast())

	menu := e.live()
	e.send(e.file(6, "a.heic", "image/heic", nil, 1))
	require.Contains(t, e.last().text, "Остальное на месте")
	require.Equal(t, menu, e.live())

	e.send(e.file(7, "huge.jpg", "image/jpeg", nil, tg.MaxFileBytes))
	require.Contains(t, e.last().text, "Этот файл не взял: все вместе были бы больше 20\u00a0МБ")

	e.tap("Собрать PDF")
	require.Equal(t, []string{"file-id-3", "file-id-5"}, e.files.all(), "in the order of the messages")
}

func TestFile_pageLimit(t *testing.T) {
	e := newEnv(t, allOn()...)
	for i := range 20 {
		e.send(e.picture(i+1, 8, 8))
	}
	require.Contains(t, e.live().text, "В PDF будет 20\u00a0страниц, больше не поместится")

	e.send(e.picture(21, 8, 8))

	require.Contains(t, e.last().text, "Этот файл не взял: в один PDF помещается до 20\u00a0страниц")
	require.Equal(t, []string{"Собрать PDF", "Отмена"}, labels(e.live()))
}

// Without the PDF there is nothing to do with two images, so the next one
// replaces the first.
func TestFile_replacesWithoutPDF(t *testing.T) {
	e := newEnv(t, toolsbot.OpWebPJPG)
	e.send(e.file(1, "a.webp", "image/webp", nil, 10))
	e.send(e.file(2, "b.webp", "image/webp", nil, 10))
	e.tap("В JPG")
	require.Equal(t, []string{"file-id-2"}, e.files.all())
}
