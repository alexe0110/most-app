package telegram_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"html"
	"image"
	"image/png"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-pdf/fpdf"
	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

const (
	info  = "О файле"
	clean = "Очистить метаданные"
)

// document sends a file of the engine's tests under its own name and type.
func (e *env) document(name string) {
	e.t.Helper()
	mime := map[string]string{".jpg": "image/jpeg", ".heic": "image/heic", ".pdf": "application/pdf", ".docx": ""}[filepath.Ext(name)]
	e.send(e.file(1, name, mime, fixture(e.t, name), 0))
}

func TestInfo_screen(t *testing.T) {
	tests := []struct {
		file string
		want []string
	}{
		{"gps.jpg", []string{"<code>gps</code> · JPG", "Геолокация", "Проверяю: EXIF", "Может остаться: "}},
		{"gps.heic", []string{"HEIC", "Геолокация", "Может остаться: миниатюры"}},
		{"word.pdf", []string{"PDF", "Может остаться: аннотации"}},
		{"author.docx", []string{"DOCX", "Автор", "Может остаться: комментарии"}},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			e := newEnv(t, metadataOn()...)
			e.document(tt.file)

			e.tap(info)

			screen := e.live()
			for _, want := range tt.want {
				require.Contains(t, screen.text, want)
			}
			require.True(t, screen.html)
			require.False(t, screen.preview, "no address of the file is opened")
			require.Equal(t, []string{clean, "К действиям"}, labels(screen))
			require.Len(t, e.messages(), 1, "nothing else says that it is done")
			require.Equal(t, []string{"done"}, e.outcomes())

			e.tap(clean)
			require.Contains(t, e.result().text, "Это очищенная копия, оригинал остался в чате")
			require.Equal(t, screen.text, e.messages()[0].text, "what was found stays in the chat")
			require.Equal(t, []string{"done", "done"}, e.outcomes())
		})
	}
}

func TestInfo_actions(t *testing.T) {
	e := newEnv(t, append(pdfsOn(), toolsbot.OpFileInfo)...)
	e.document("word.pdf")
	e.tap(info)
	screen := e.live()
	require.Equal(t, []string{"К действиям"}, labels(screen), "cleaning is switched off")

	e.tap("К действиям")

	require.Equal(t, screen.text, e.messages()[0].text)
	require.Contains(t, labels(e.live()), info)
	require.Contains(t, labels(e.live()), "Повернуть")
}

// The screen shows what the file says about itself as text, whatever it is.
func TestInfo_escapes(t *testing.T) {
	const author = `<a href="https://evil.example">&</a>`
	e := newEnv(t, metadataOn()...)
	p := fpdf.New("P", "mm", "A4", "")
	p.SetAuthor(author, true)
	p.AddPage()
	var data bytes.Buffer
	require.NoError(t, p.Output(&data))
	e.send(e.file(1, `<b>&x.pdf`, "application/pdf", data.Bytes(), 0))

	e.tap(info)

	require.Contains(t, e.live().text, html.EscapeString(author))
	require.Contains(t, e.live().text, "<code>&lt;b&gt;&amp;x</code>")
	require.NotContains(t, e.live().text, "<a href")
}

// A list too long for a message goes whole as a text file.
func TestInfo_longList(t *testing.T) {
	const refused = `{"ok":false,"error_code":400,"description":"Bad Request: file is wrong"}`
	for name, answer := range map[string]string{"sent": "", "refused: the screen is there all the same": refused} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, metadataOn()...)
			e.send(e.file(1, "a.png", "image/png", pngWithText(t, 300), 0))
			e.api.answers["sendDocument"] = answer

			e.tap(info)

			require.Contains(t, e.live().text, "…и ещё")
			require.Equal(t, []string{"done"}, e.outcomes())
			if answer != "" {
				require.Contains(t, e.logs.String(), "send field list")
				return
			}
			require.Equal(t, "metadata-a.txt", e.result().name)
			require.Contains(t, string(e.result().data), "key299")
		})
	}
}

// pngWithText is a PNG with n text fields.
func pngWithText(t *testing.T, n int) []byte {
	t.Helper()
	var out bytes.Buffer
	require.NoError(t, png.Encode(&out, image.NewGray(image.Rect(0, 0, 1, 1))))
	const ihdrEnd = 8 + 25
	chunks := append([]byte(nil), out.Bytes()[:ihdrEnd]...)
	for i := range n {
		body := fmt.Appendf(nil, "tEXtkey%d\x00%s", i, strings.Repeat("v", 20))
		chunks = binary.BigEndian.AppendUint32(chunks, uint32(len(body)-4))
		chunks = append(chunks, body...)
		chunks = binary.BigEndian.AppendUint32(chunks, crc32.ChecksumIEEE(body))
	}
	return append(chunks, out.Bytes()[ihdrEnd:]...)
}

func TestClean(t *testing.T) {
	tests := []struct{ file, wantName string }{
		{"gps.jpg", "gps-очищен.jpg"}, {"gps.heic", "gps-очищен.heic"}, {"word.pdf", "word-очищен.pdf"}, {"author.docx", "author-очищен.docx"},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			e := newEnv(t, metadataOn()...)
			e.document(tt.file)

			e.tap(clean)

			res := e.result()
			require.Equal(t, tt.wantName, res.name)
			require.Regexp(t, `^<b>Готово</b>\n(JPG|HEIC|PDF · 1\x{a0}стр\.|DOCX) · \d+\x{a0}КБ\nЭто очищенная копия, оригинал остался в чате\nУбрал \d+\x{a0}пол.*\nПроверил копию — не нашёл: .*Может остаться: `, res.text)
			left, err := convert.Inspect(t.Context(), res.data)
			require.NoError(t, err)
			require.True(t, left.Clean())
			require.Equal(t, []string{"done"}, e.outcomes())
		})
	}
}

// The copy is named by what is inside, not by the declared type.
func TestClean_otherInside(t *testing.T) {
	e := newEnv(t, metadataOn()...)
	e.send(e.file(1, "a.docx", "", fixture(t, "gps.jpg"), 0))

	e.tap(clean)

	require.Equal(t, "a-очищен.jpg", e.result().name)
}

// Why there is no copy, each in its own words; the screen says it before it is asked.
func TestClean_refused(t *testing.T) {
	cleaned, err := convert.Strip(t.Context(), fixture(t, "gps.jpg"))
	require.NoError(t, err)
	tests := []struct {
		name, mime string
		data       []byte
		screen     string // what «О файле» says about it
		want       string
		outcome    string
	}{
		{"nothing to clean", "image/jpeg", cleaned, "Не нашёл метаданных, которые умею проверять", "Очищать нечего", "nothing_to_clean"},
		{"signed", "application/pdf", fixture(t, "pdf_active.pdf"), "электронная подпись", "В файле есть электронная подпись", "signed"},
		{"an owner password", "application/pdf", lockedPDF(t, ""), "очистить такой файл не могу", "Файл зашифрован: прочитать метаданные можно", "encrypted"},
		{"a user password", "application/pdf", lockedPDF(t, "user"), "метаданные не прочитать", "Файл защищён паролем", "encrypted"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, metadataOn()...)
			e.send(e.file(1, "a", tt.mime, tt.data, 0))
			e.tap(info)
			require.Contains(t, e.live().text, tt.screen)
			require.Equal(t, []string{"К действиям"}, labels(e.live()))

			e.tap("К действиям")
			e.tap(clean)

			require.True(t, strings.HasPrefix(e.live().text, "⚠️ <b>Не получилось</b>\n"+tt.want), e.live().text)
			require.Equal(t, []string{info, clean, "Отмена"}, labels(e.live()))
			require.Equal(t, []string{"done", tt.outcome}, e.outcomes())
		})
	}
}

// The declared type only decides what is offered.
func TestMetadata_otherInside(t *testing.T) {
	tests := []struct {
		name, mime string
		data       []byte
		want       string
		outcome    string
	}{
		{"a JPG called a DOCX", "", fixture(t, "gps.jpg"), "<code>a</code> · JPG", "done"},
		{"a JPG called a PDF", "application/pdf", fixture(t, "gps.jpg"), "<code>a</code> · JPG", "done"},
		{"not a known format", "", []byte("text"), "Внутри файла не тот формат", "unsupported"},
		{"a broken PDF", "application/pdf", []byte("%PDF-1.4 text"), "Не смог прочитать файл", "unreadable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, metadataOn()...)
			e.send(e.file(1, "a.docx", tt.mime, tt.data, 0))
			e.tap(info)
			require.Contains(t, e.live().text, tt.want)
			require.Equal(t, []string{tt.outcome}, e.outcomes())
		})
	}
}

// Control characters of a value do not reach the screen.
func TestInfo_controlCharacters(t *testing.T) {
	e := newEnv(t, metadataOn()...)
	p := fpdf.New("P", "mm", "A4", "")
	p.SetAuthor("before\x00\x07\x1b\u202eafter", true)
	p.AddPage()
	var data bytes.Buffer
	require.NoError(t, p.Output(&data))
	e.send(e.file(1, "a\x00\u202e\nb.pdf", "application/pdf", data.Bytes(), 0))

	e.tap(info)

	require.Contains(t, e.live().text, "before")
	require.Contains(t, e.live().text, "<code>a b</code>")
	require.NotRegexp(t, `[\x00-\x09\x0b-\x1f\x{202e}]`, e.live().text)
}

// «О файле» is an operation like any other: a file sent after it starts a new draft.
func TestInfo_thenAnotherFile(t *testing.T) {
	const noAnswer = `{"ok":false,"error_code":502,"description":"Bad Gateway"}`
	jpg := func(e *env, msg int) *models.Update {
		return e.file(msg, "a.jpg", "image/jpeg", fixture(e.t, "gps.jpg"), 0)
	}
	pdf := func(e *env, msg int) *models.Update { return e.pdf(msg, 100) }
	tests := []struct {
		name   string
		file   func(e *env, msg int) *models.Update
		answer string // of Telegram to the screen
		want   string
	}{
		{"a JPG", jpg, "", "Что сделать с фото?"},
		{"a PDF", pdf, "", "Что сделать с PDF?"},
		{"a JPG, the screen may not have arrived", jpg, noAnswer, "Что сделать с фото?"},
		{"a PDF, the screen may not have arrived", pdf, noAnswer, "Что сделать с PDF?"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, everythingOn()...)
			e.send(tt.file(e, 1))
			e.api.answers["sendMessage"] = tt.answer
			e.tap(info)
			delete(e.api.answers, "sendMessage")
			old := e.live()

			e.send(tt.file(e, 2))

			require.Contains(t, e.live().text, tt.want)
			for _, label := range labels(old) {
				e.send(e.press(old, label))
				require.Equal(t, moved, e.toast())
			}
			e.tap(info)
			require.Equal(t, []string{"file-id-1", "file-id-2"}, e.files.all())
		})
	}
}

// The screen counts as delivered only when Telegram says so, like a file.
func TestInfo_delivery(t *testing.T) {
	tests := []struct {
		name, answer string
		want         string
		menu         []string
		outcome      string
	}{
		{"refused", `{"ok":false,"error_code":400,"description":"Bad Request: can't parse entities"}`,
			"Результат готов, но отправить не вышло", []string{info, clean, "Отмена"}, "not_sent"},
		{"no answer", `{"ok":false,"error_code":502,"description":"Bad Gateway"}`,
			"Не знаю, дошёл ли результат", []string{again}, "delivery_unknown"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, metadataOn()...)
			e.document("gps.jpg")
			e.api.answers["sendMessage"] = tt.answer

			e.tap(info)

			require.Contains(t, e.live().text, tt.want)
			require.Equal(t, tt.menu, labels(e.live()))
			require.Equal(t, []string{tt.outcome}, e.outcomes(), "no retry of its own")

			delete(e.api.answers, "sendMessage")
			if tt.outcome == "delivery_unknown" {
				e.tap(again)
			}
			e.tap(info)
			require.Equal(t, []string{tt.outcome, "done"}, e.outcomes())
		})
	}
}
