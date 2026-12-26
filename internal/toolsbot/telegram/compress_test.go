package telegram_test

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"math/rand"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

// job is what the converter was asked to compress to.
type job struct {
	maxBytes int
	format   convert.Format
}

// noting is a converter that compresses anything to one byte and notes what was asked.
type noting struct {
	toolsbot.Converter
	mu   *sync.Mutex
	jobs *[]job
}

func (n noting) Compress(_ context.Context, _ []byte, maxBytes int, format convert.Format) (toolsbot.File, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	*n.jobs = append(*n.jobs, job{maxBytes, format})
	return toolsbot.File{Data: []byte("x")}, nil
}

// withNoting is the bot whose compressions are noted in the slice it returns.
func withNoting(t *testing.T) (*env, *[]job) {
	t.Helper()
	jobs := &[]job{}
	e := newEnv(t, everythingOn()...)
	e.conv = noting{mu: &sync.Mutex{}, jobs: jobs}
	e.restart()
	return e, jobs
}

// sendImage sends an image file of the type of its name.
func (e *env) sendImage(name string, size int) {
	e.t.Helper()
	mime := "image/jpeg"
	if strings.HasSuffix(name, ".png") {
		mime = "image/png"
	}
	e.send(e.file(1, name, mime, []byte("image"), size))
}

// askedSize is the bot at the question about a size of one's own.
func askedSize(t *testing.T, e *env, name string) {
	t.Helper()
	e.sendImage(name, 3*mb)
	e.tap(compress)
	e.tap(ownSize)
	require.Equal(t, "<b>До какого размера сжать?</b>\nНапиши размер в килобайтах, целым числом от 1\u00a0КБ до 20480\u00a0КБ. Например: 300.", e.live().text)
	require.Equal(t, []string{"Назад", "Отмена"}, labels(e.live()))
}

func TestCompress_steps(t *testing.T) {
	const one, two, five = "1\u00a0МБ", "2\u00a0МБ", "5\u00a0МБ"
	const sizeHead, formatHead = "<b>До какого размера сжать?</b>\n", "<b>В каком формате прислать?</b>\nСожму до "
	type screen struct {
		tap, answer string // one of the two leads here
		text        string // how it begins
		menu        []string
	}
	sizes := func(size string, offered ...string) screen {
		return screen{tap: compress, text: sizeHead + size, menu: append(offered, ownSize, "Назад", "Отмена")}
	}
	formats := func(tap, answer, size string) screen {
		return screen{tap: tap, answer: answer, text: formatHead + size + ", если получится.", menu: []string{"JPG", "PNG", "Назад", "Отмена"}}
	}
	question := screen{tap: ownSize, text: sizeHead + "Напиши", menu: []string{"Назад", "Отмена"}}
	tests := []struct {
		name, file string
		size       int
		screens    []screen
		finish     string // the last tap, "" when the last screen is the end or a text ends it
		answer     string
		want       []job
		result     string // the name of the file
	}{
		{name: "a JPG to a size", file: "a.jpg", size: 3 * mb, screens: []screen{sizes("JPG · 3,0\u00a0МБ", one, two)}, finish: two,
			want: []job{{2 * mb, convert.JPEG}}, result: "a-сжатый.jpg"},
		{name: "a JPG to a size of one's own", file: "a.jpg", size: 6 * mb, screens: []screen{sizes("JPG · 6,0\u00a0МБ", one, two, five), question}, answer: "300",
			want: []job{{300 << 10, convert.JPEG}}, result: "a-сжатый.jpg"},
		{name: "a small JPG has only a size of one's own", file: "a.jpg", size: 840 << 10, screens: []screen{sizes("JPG · 840\u00a0КБ"), question}, answer: "300",
			want: []job{{300 << 10, convert.JPEG}}, result: "a-сжатый.jpg"},
		{name: "an unknown size", file: "a.jpg", screens: []screen{sizes("JPG", one, two, five)}, finish: five,
			want: []job{{5 * mb, convert.JPEG}}, result: "a-сжатый.jpg"},
		{name: "a PNG to PNG", file: "a.png", size: 3 * mb, screens: []screen{sizes("PNG", one, two), formats(one, "", one)}, finish: "PNG",
			want: []job{{mb, convert.PNG}}, result: "a-сжатый.png"},
		{name: "a PNG to JPG", file: "a.png", size: 3 * mb, screens: []screen{sizes("PNG", one, two), formats(two, "", two)}, finish: "JPG",
			want: []job{{2 * mb, convert.JPEG}}, result: "a-сжатый.jpg"},
		{name: "a PNG to a size of one's own", file: "a.png", size: 3 * mb, screens: []screen{sizes("PNG", one, two), question, formats("", "300", "300\u00a0КБ")}, finish: "PNG",
			want: []job{{300 << 10, convert.PNG}}, result: "a-сжатый.png"},
		{name: "back from the formats to another size", file: "a.png", size: 3 * mb, screens: []screen{
			sizes("PNG", one, two), formats(two, "", two), {tap: "Назад", text: sizeHead, menu: []string{one, two, ownSize, "Назад", "Отмена"}}, formats(one, "", one),
		}, finish: "PNG", want: []job{{mb, convert.PNG}}, result: "a-сжатый.png"},
		{name: "back from the question and the sizes", file: "a.jpg", size: 3 * mb, screens: []screen{
			sizes("JPG", one, two), question, {tap: "Назад", text: sizeHead, menu: []string{one, two, ownSize, "Назад", "Отмена"}},
			{tap: "Назад", text: "🖼️ <b>Что сделать с фото?</b>", menu: []string{toPDF, compress, info, clean, "Отмена"}},
		}},
		{name: "canceled at the sizes", file: "a.jpg", size: 3 * mb, screens: []screen{sizes("JPG", one, two), {tap: "Отмена", text: dropped}}},
		{name: "canceled at the formats", file: "a.png", size: 3 * mb, screens: []screen{sizes("PNG", one, two), formats(one, "", one), {tap: "Отмена", text: dropped}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, jobs := withNoting(t)
			e.sendImage(tt.file, tt.size)

			for _, s := range tt.screens {
				if s.tap != "" {
					e.tap(s.tap)
				} else {
					e.send(text(s.answer))
				}
				require.True(t, strings.HasPrefix(e.last().text, s.text), e.last().text)
				require.ElementsMatch(t, s.menu, labels(e.last()))
			}
			require.Empty(t, e.files.all(), "nothing is downloaded before the last choice")
			if tt.finish != "" {
				e.tap(tt.finish)
			}
			if tt.answer != "" {
				e.send(text(tt.answer))
			}

			require.ElementsMatch(t, tt.want, *jobs)
			if tt.result != "" {
				require.Equal(t, tt.result, e.result().name)
				require.Equal(t, []string{"done"}, e.outcomes())
			}
		})
	}
}

// A size that is not a whole number of kilobytes within the limits is explained, and the
// question stays.
func TestCompress_typedSize(t *testing.T) {
	tests := []struct {
		typed string
		want  int // in kilobytes, 0 for a refusal
	}{
		{"1", 1},
		{" 300\n", 300},
		{"20480", 20480},
		{"0", 0},
		{"-5", 0},
		{"20481", 0},
		{"99999999999999999999", 0},
		{"1.5", 0},
		{"300 КБ", 0},
		{"триста", 0},
		{"<b>300</b>", 0},
		{" ", 0},
		{"/size", 0},
	}
	for _, tt := range tests {
		t.Run(tt.typed, func(t *testing.T) {
			e, jobs := withNoting(t)
			askedSize(t, e, "a.jpg")
			question := e.live()

			e.send(text(tt.typed))

			if tt.want > 0 {
				require.Equal(t, []job{{tt.want << 10, convert.JPEG}}, *jobs)
				require.Equal(t, question.text, e.messages()[0].text, "the question answered stays")
				return
			}
			require.Empty(t, *jobs)
			require.Equal(t, "Такой размер не подходит: нужно целое число от 1\u00a0КБ до 20480\u00a0КБ.\n\n"+question.text, e.live().text)
			e.send(text("300"))
			require.Equal(t, []job{{300 << 10, convert.JPEG}}, *jobs)
		})
	}
}

// Two answers at once ask about the format once.
func TestCompress_answeredTwice(t *testing.T) {
	for range 20 {
		e, _ := withNoting(t)
		askedSize(t, e, "a.png")

		var both sync.WaitGroup
		for range 2 {
			both.Go(func() { e.send(text("300")) })
		}
		both.Wait()

		require.Equal(t, []string{"JPG", "PNG", "Назад", "Отмена"}, labels(e.live()))
	}
}

// The menu of an earlier version had the sizes right under the file: such a button still
// compresses, and one for a format before there is a size does nothing.
func TestCompress_codesOutOfPlace(t *testing.T) {
	tests := []struct {
		name, file, code string
		want             []job
		menu             []string // of the live message after it
		toast            string
	}{
		{"a size for a JPG", "a.jpg", "c2", []job{{2 * mb, convert.JPEG}}, []string{again}, ""},
		{"a size for a PNG", "a.png", "c2", nil, []string{"JPG", "PNG", "Назад", "Отмена"}, ""},
		{"a format without a size", "a.png", "aspng", nil, []string{toPDF, compress, info, clean, "Отмена"}, moved},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, jobs := withNoting(t)
			e.sendImage(tt.file, 3*mb)
			tap := e.press(e.live(), "Отмена")
			tap.CallbackQuery.Data = strings.Replace(tap.CallbackQuery.Data, ":x:", ":"+tt.code+":", 1)

			e.send(tap)

			require.Equal(t, tt.toast, e.toast())
			require.ElementsMatch(t, tt.want, *jobs)
			require.Equal(t, tt.menu, labels(e.live()))
		})
	}
}

// The real engine: a PNG stays one and its target is out of reach.
func TestCompress_missed(t *testing.T) {
	img := image.NewGray(image.Rect(0, 0, 600, 600))
	rng := rand.New(rand.NewSource(1))
	for i := range img.Pix {
		img.Pix[i] = byte(rng.Intn(256))
	}
	var data bytes.Buffer
	require.NoError(t, png.Encode(&data, img))
	e := newEnv(t, photosOn()...)
	e.send(e.file(1, "шум.png", "image/png", data.Bytes(), data.Len()))
	e.tap(compress)
	e.tap(ownSize)
	e.send(text("1"))

	e.tap("PNG")

	res := e.result()
	require.Equal(t, "шум-сжатый.png", res.name)
	_, err := png.DecodeConfig(bytes.NewReader(res.data))
	require.NoError(t, err)
	require.Regexp(t, `^<b>Готово</b>\nPNG · \d+\x{a0}КБ · было \d+\x{a0}КБ\nДо 1\x{a0}КБ сжать не вышло: меньше не получилось$`, res.text)
	require.Equal(t, []string{"done"}, e.outcomes())
}
