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
	const photoHead, pdfHead, fileHead = "🖼️ <b>Что сделать с фото?</b>\n", "📄 <b>Что сделать с PDF?</b>\n", "📄 <b>Что сделать с файлом?</b>\n"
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
		{"a photo", photosOn(), func(e *env) *models.Update { return e.picture(1, 20, 40) }, photoHead + "JPG · 20×40 · 1\u00a0КБ\n\nМожно прислать ещё фото", []string{toPDF, "Отмена"}},
		{"the still of a live photo", photosOn(), live([]models.PhotoSize{{FileID: "still", FileSize: 1}}), photoHead, []string{toPDF, "Отмена"}},
		{"a live photo without a still", photosOn(), live(nil), "Этот файл не взял: обрабатываю только JPG, PNG и WEBP", nil},
		{"a JPG", photosOn(), doc("a.jpg", "image/jpeg", 3*mb), photoHead + "JPG · 3,0\u00a0МБ\n\n", []string{toPDF, compress, "Отмена"}},
		{"a WebP of an unknown size", photosOn(), doc("a.webp", "image/webp", 0), photoHead + "WEBP\n\n", []string{toPDF, compress, "В JPG", "Отмена"}},
		{"compression only", []toolsbot.Operation{toolsbot.OpCompress}, doc("a.png", "image/png", 6*mb), photoHead, []string{compress, "Отмена"}},
		{"nothing to do", []toolsbot.Operation{toolsbot.OpCompress}, doc("a.png", "image/png", 10), "С этим файлом мне сейчас нечего сделать", nil},
		{"at the limit", photosOn(), doc("a.png", "image/png", tg.MaxFileBytes), photoHead, []string{toPDF, compress, "Отмена"}},
		{"over the limit", photosOn(), doc("a.png", "image/png", tg.MaxFileBytes+1), "Этот файл не взял: больше 20\u00a0МБ", nil},
		{"HEIC", photosOn(), doc("a.heic", "image/heic", 10), "Этот файл не взял: HEIC, HEIF и AVIF", nil},
		{"HEIC without a type", photosOn(), doc("a.HEIC", "", 10), "Этот файл не взял: HEIC, HEIF и AVIF", nil},
		{"a PDF", photosOn(), doc("a.pdf", "application/pdf", 10), "Этот файл не взял: обрабатываю только JPG, PNG и WEBP", nil},
		{"a .jpg under a foreign type", photosOn(), doc("a.jpg", "application/octet-stream", 10), "Этот файл не взял: обрабатываю только JPG, PNG и WEBP", nil},
		{"a GIF file", photosOn(), doc("a.gif", "image/gif", 10), "Этот файл не взял: обрабатываю только JPG, PNG и WEBP", nil},
		{"an animation", photosOn(), func(*env) *models.Update {
			return message(func(m *models.Message) {
				m.Animation = &models.Animation{FileID: "gif"}
				m.Document = &models.Document{FileID: "gif", MimeType: "image/png"}
			})
		}, "Голосовые, видео, стикеры", nil},
		{"PDFs only, a photo", pdfsOn(), func(e *env) *models.Update { return e.picture(1, 20, 40) }, "Этот файл не взял: обрабатываю только PDF.", nil},
		{"PDFs only, HEIC", pdfsOn(), doc("a.heic", "image/heic", 10), "Этот файл не взял: обрабатываю только PDF.", nil},
		{"PDFs only, a PDF", pdfsOn(), doc("a.pdf", "application/pdf", 10), pdfHead + "PDF · 1\u00a0КБ\n\nМожно прислать ещё PDF: склею все в один, до 20\u00a0файлов.",
			[]string{"Повернуть", "Оставить страницы", "Убрать страницы", "Отмена"}},
		{"a PDF known by its name", pdfsOn(), doc("a.PDF", "application/octet-stream", 10), pdfHead, []string{"Повернуть", "Оставить страницы", "Убрать страницы", "Отмена"}},
		{"a PDF over the limit", pdfsOn(), doc("a.pdf", "application/pdf", tg.MaxFileBytes+1), "Этот файл не взял: больше 20\u00a0МБ", nil},
		{"merging only", []toolsbot.Operation{toolsbot.OpPDFMerge}, doc("a.pdf", "application/pdf", 10), "📄 <b>Пришли ещё PDF</b>\nPDF · 1\u00a0КБ\n\nСклею все в один, до 20\u00a0файлов.", []string{"Отмена"}},
		{"rotating only", []toolsbot.Operation{toolsbot.OpPDFRotate}, doc("a.pdf", "application/pdf", 10), pdfHead, []string{"Повернуть", "Отмена"}},
		{"metadata only, a PDF", metadataOn(), doc("a.pdf", "application/pdf", 10), pdfHead, []string{"О файле", "Очистить метаданные", "Отмена"}},
		{"metadata only, DOCX", metadataOn(), doc("a.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", 10),
			fileHead, []string{"О файле", "Очистить метаданные", "Отмена"}},
		{"metadata only, XLSX without a type", metadataOn(), doc("a.xlsx", "", 10), fileHead, []string{"О файле", "Очистить метаданные", "Отмена"}},
		{"looking only, HEIC", []toolsbot.Operation{toolsbot.OpFileInfo}, doc("a.heic", "image/heic", 10), fileHead, []string{"О файле", "Отмена"}},
		{"metadata only, an old DOC", metadataOn(), doc("a.doc", "application/msword", 10), "Этот файл не взял: обрабатываю только JPG, PNG, WEBP, HEIC, PDF, DOCX, XLSX и PPTX.", nil},
		{"metadata only, a photo", metadataOn(), func(e *env) *models.Update { return e.picture(1, 20, 40) }, "Исходных метаданных в сжатом фото нет", nil},
		{"everything, a JPG", everythingOn(), doc("a.jpg", "image/jpeg", 10), photoHead, []string{toPDF, "О файле", "Очистить метаданные", "Отмена"}},
		{"everything, a photo", everythingOn(), func(e *env) *models.Update { return e.picture(1, 20, 40) },
			photoHead + "JPG · 20×40 · 1\u00a0КБ\n\nМожно прислать ещё фото: соберу всё в один PDF, до 20\u00a0страниц.\n\nИсходных метаданных", []string{toPDF, "Отмена"}},
		{"everything, AVIF", everythingOn(), doc("a.avif", "image/avif", 10), "Этот файл не взял: обрабатываю только JPG", nil},
		{"PDF only, a WebP", []toolsbot.Operation{toolsbot.OpPhotoPDF}, doc("a.webp", "image/webp", 10), photoHead, []string{toPDF, "Отмена"}},
		{"to JPG only, a WebP", []toolsbot.Operation{toolsbot.OpWebPJPG}, doc("a.webp", "image/webp", 10), photoHead, []string{"В JPG", "Отмена"}},
		{"to JPG only, a JPG", []toolsbot.Operation{toolsbot.OpWebPJPG}, doc("a.jpg", "image/jpeg", 10), "С этим файлом мне сейчас нечего сделать", nil},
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
	e := newEnv(t, photosOn()...)
	e.send(e.picture(5, 20, 40))
	first := e.live()
	e.send(e.picture(3, 40, 40))
	require.Equal(t, []string{"Собрать PDF", "Отмена"}, labels(e.live()))

	e.send(e.press(first, toPDF))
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
	e := newEnv(t, photosOn()...)
	for i := range 20 {
		e.send(e.picture(i+1, 8, 8))
	}
	require.Contains(t, e.live().text, "<b>В PDF будет 20\u00a0страниц</b>\nСоберу в том порядке, в котором ты прислал фото. Больше не поместится.")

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
