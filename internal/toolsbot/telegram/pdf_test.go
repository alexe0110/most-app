package telegram_test

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/go-pdf/fpdf"
	"github.com/go-telegram/bot/models"
	pdfapi "github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/stretchr/testify/require"
)

// testPDF has one page per width (in mm), so a page is known by its width.
func testPDF(t testing.TB, widths ...int) []byte {
	t.Helper()
	p := fpdf.New("P", "mm", "A4", "")
	for _, w := range widths {
		p.AddPageFormat("P", fpdf.SizeType{Wd: float64(w), Ht: 300})
	}
	var out bytes.Buffer
	require.NoError(t, p.Output(&out))
	return out.Bytes()
}

// pagesOf lists the width in mm and the rotation in degrees of every page.
func pagesOf(t testing.TB, pdf []byte) (widths, rotations []int) {
	t.Helper()
	doc, err := pdfapi.ReadAndValidate(t.Context(), bytes.NewReader(pdf), model.NewStatelessConfiguration())
	require.NoError(t, err)
	for page := 1; page <= doc.PageCount; page++ {
		_, _, attrs, err := doc.PageDict(t.Context(), page, false)
		require.NoError(t, err)
		widths = append(widths, int(math.Round(attrs.MediaBox.Width()*25.4/72)))
		rotations = append(rotations, attrs.Rotate)
	}
	return widths, rotations
}

// lockedPDF is word.pdf behind passwords; with an empty user password only the owner's
// one is left, and the file still reads in full.
func lockedPDF(t testing.TB, userPassword string) []byte {
	t.Helper()
	conf := model.NewStatelessConfiguration()
	conf.UserPW, conf.OwnerPW = userPassword, "owner"
	var out bytes.Buffer
	require.NoError(t, pdfapi.Encrypt(t.Context(), bytes.NewReader(fixture(t, "word.pdf")), &out, conf))
	return out.Bytes()
}

// fixture is a file of the engine's own tests.
func fixture(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("../../platform/convert/testdata/" + name)
	require.NoError(t, err)
	return data
}

// pdf is a message with a PDF of a page per width.
func (e *env) pdf(msg int, widths ...int) *models.Update {
	return e.file(msg, fmt.Sprintf("Файл %d.pdf", msg), "application/pdf", testPDF(e.t, widths...), 0)
}

func TestPDF_rotate(t *testing.T) {
	for label, degrees := range map[string]int{"90°": 90, "180°": 180, "270°": 270} {
		t.Run(label, func(t *testing.T) {
			e := newEnv(t, pdfsOn()...)
			e.send(e.pdf(1, 100, 120))
			e.tap("Повернуть")
			require.Empty(t, e.files.all(), "nothing is downloaded before a choice")
			require.Equal(t, []string{"90°", "180°", "270°", "Назад", "Отмена"}, labels(e.live()))

			e.tap(label)

			widths, rotations := pagesOf(t, e.result().data)
			require.Equal(t, []int{100, 120}, widths)
			require.Equal(t, []int{degrees, degrees}, rotations)
			require.Equal(t, "Файл 1-изменён.pdf", e.result().name)
			require.Regexp(t, `^<b>Готово</b>\nPDF · 2\x{a0}стр\. · \d+\x{a0}КБ$`, e.result().text)
			require.Equal(t, []string{again}, labels(e.live()))
			require.Equal(t, []string{"done"}, e.outcomes())
		})
	}
}

// The caption tells about a signature only when a source has one.
func TestPDF_signed(t *testing.T) {
	const lost = "\nЭлектронная подпись или метка времени исходного файла в этом PDF не действует, оригинал остался в чате"
	signed, plain := fixture(t, "pdf_active.pdf"), fixture(t, "word.pdf")
	tests := []struct {
		name  string
		files [][]byte
		tap   []string
		lost  bool
	}{
		{"rotated", [][]byte{signed}, []string{"Повернуть", "90°"}, true},
		{"merged, one of the files is signed", [][]byte{plain, signed}, []string{"Склеить"}, true},
		{"merged, none is signed", [][]byte{plain, plain}, []string{"Склеить"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, pdfsOn()...)
			for i, data := range tt.files {
				e.send(e.file(i+1, "a.pdf", "application/pdf", data, 0))
			}

			for _, label := range tt.tap {
				e.tap(label)
			}

			require.Equal(t, []string{"done"}, e.outcomes())
			require.Equal(t, tt.lost, strings.HasSuffix(e.result().text, lost), e.result().text)
			require.Equal(t, tt.lost, strings.Contains(e.result().text, "подпись"))
		})
	}
}

// PDFs come one by one, in any order and one of them twice.
func TestPDF_merge(t *testing.T) {
	e := newEnv(t, pdfsOn()...)
	e.send(e.pdf(3, 130))
	e.send(e.pdf(1, 100, 110))
	e.send(e.pdf(2, 120))
	e.send(e.pdf(2, 120))
	require.Contains(t, e.live().text, "<b>Склею 3\u00a0файла</b>\nВ том порядке")
	require.Equal(t, []string{"Склеить", "Отмена"}, labels(e.live()))

	e.tap("Склеить")

	widths, _ := pagesOf(t, e.result().data)
	require.Equal(t, []int{100, 110, 120, 130}, widths)
	require.Equal(t, "Файл 1-изменён.pdf", e.result().name)
	require.Equal(t, []string{"done"}, e.outcomes())
}

func TestPDF_mergeLimit(t *testing.T) {
	e := newEnv(t, pdfsOn()...)
	for i := range 20 {
		e.send(e.pdf(i+1, 100))
	}
	require.Contains(t, e.live().text, "<b>Склею 20\u00a0файлов</b>\nВ том порядке, в котором ты их прислал. Больше за раз не возьму.")

	e.send(e.pdf(21, 100))

	require.Contains(t, e.last().text, "Этот файл не взял: за раз склеиваю до 20\u00a0файлов.")
	require.Equal(t, []string{"Склеить", "Отмена"}, labels(e.live()))
	e.send(e.file(22, "big.pdf", "application/pdf", nil, 20*mb))
	require.Contains(t, e.last().text, "Остальное на месте")
}

// What cannot be worked on is refused with its reason, and the draft stays.
func TestPDF_failure(t *testing.T) {
	good := testPDF(t, 100)
	half := testPDF(t, make([]int, 251)...)
	tests := []struct {
		name    string
		files   [][]byte
		tap     []string
		want    string
		outcome string
	}{
		{"broken", [][]byte{[]byte("%PDF-1.4 text")}, []string{"Повернуть", "90°"}, "Не смог открыть PDF: файл повреждён или защищён паролем.", "unreadable"},
		{"behind a password", [][]byte{lockedPDF(t, "user")}, []string{"Повернуть", "90°"}, "Не смог открыть PDF: файл повреждён или защищён паролем.", "unreadable"},
		{"one of several is behind a password", [][]byte{good, lockedPDF(t, "user")}, []string{"Склеить"}, "PDF не склеил: один из файлов", "unreadable"},
		{"one of several forbids changes", [][]byte{good, lockedPDF(t, "")}, []string{"Склеить"}, "PDF не склеил: в одном из файлов запрещены изменения. Отмени и пришли остальные без него.", "encrypted"},
		{"too many pages together", [][]byte{half, half}, []string{"Склеить"}, "Вместе слишком много страниц: в один PDF помещается до 500\u00a0страниц.", "too_many_pages"},
		{"the pages cannot be counted", [][]byte{[]byte("text")}, []string{"Оставить страницы"}, "Не смог открыть PDF", "unreadable"},
		{"too large together", [][]byte{good, make([]byte, 20*mb)}, []string{"Склеить"}, "Файлы вместе больше 20\u00a0МБ", "too_large"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, pdfsOn()...)
			for i, data := range tt.files {
				e.send(e.file(i+1, "a.pdf", "application/pdf", data, 0))
			}
			menu := labels(e.live())

			for _, label := range tt.tap {
				e.tap(label)
			}

			require.Contains(t, e.live().text, tt.want)
			require.Equal(t, menu, labels(e.live()))
			require.Equal(t, []string{tt.outcome}, e.outcomes())
		})
	}
}

// Files of another kind start a draft of their own.
func TestDraft_oneKind(t *testing.T) {
	e := newEnv(t, everythingOn()...)
	e.send(e.pdf(1, 100))
	e.send(e.picture(2, 20, 40))
	require.Equal(t, []string{toPDF, "Отмена"}, labels(e.live()))
	e.send(e.file(3, "a.docx", "", fixture(t, "author.docx"), 0))
	require.Equal(t, []string{"О файле", "Очистить метаданные", "Отмена"}, labels(e.live()))
	e.send(e.file(4, "b.docx", "", fixture(t, "author.docx"), 0))
	e.tap("О файле")
	require.Equal(t, []string{"file-id-4"}, e.files.all(), "such files are taken one by one")
}

// An album of several kinds: the images are taken, the rest is named, and a part that
// comes late does not push them out.
func TestAlbum_kinds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, everythingOn()...)
		e.send(inAlbum(e.pdf(1, 100)))
		e.send(inAlbum(e.file(2, "a.jpg", "image/jpeg", testJPEG(t, 20, 40), 0)))
		e.send(inAlbum(e.file(3, "b.jpg", "image/jpeg", testJPEG(t, 20, 40), 0)))
		e.send(inAlbum(e.file(4, "a.docx", "", nil, 0)))
		wait(longerThanAnAlbum)
		require.Len(t, e.messages(), 1)
		require.True(t, strings.HasPrefix(e.live().text, "Не взял 2\u00a0файла: за раз работаю с файлами одного вида."), e.live().text)
		require.Equal(t, []string{"Собрать PDF", "Отмена"}, labels(e.live()))

		e.send(inAlbum(e.pdf(5, 100)))
		wait(longerThanAnAlbum)
		require.Contains(t, e.last().text, "Этот файл не взял: за раз работаю с файлами одного вида.")
		require.Equal(t, []string{"Собрать PDF", "Отмена"}, labels(e.live()))

		e.send(e.pdf(6, 100))
		require.Contains(t, e.live().text, "Что сделать с PDF?", "sent on its own it is a new draft")
	})
}
