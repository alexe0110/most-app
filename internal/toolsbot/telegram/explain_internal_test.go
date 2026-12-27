package telegram

import (
	"cmp"
	"errors"
	"fmt"
	"html"
	"regexp"
	"slices"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

func TestCaption(t *testing.T) {
	a := action{op: toolsbot.OpCompress, maxBytes: 1 << 20, format: convert.JPEG}
	toPNG := action{op: toolsbot.OpCompress, maxBytes: 300 << 10, format: convert.PNG}
	half, large := make([]byte, 512<<10), make([]byte, 3<<20/2)
	gps := convert.FileInfo{Type: convert.FileJPEG, Groups: []convert.GroupFields{{Group: convert.GroupLocation, Fields: make([]convert.Field, 2)}}}
	clean := action{op: toolsbot.OpFileClean}
	tests := []struct {
		name string
		a    action
		res  toolsbot.Result
		want string
	}{
		{"compressed", a, toolsbot.Result{File: toolsbot.File{Data: half}, InBytes: 3 << 20}, "<b>Готово</b>\nJPG · 512\u00a0КБ · было 3,0\u00a0МБ"},
		{"the size is out of reach", a, toolsbot.Result{File: toolsbot.File{Data: large}, InBytes: 6 << 20, Missed: true},
			"<b>Готово</b>\nJPG · 1,5\u00a0МБ · было 6,0\u00a0МБ\nДо 1\u00a0МБ сжать не вышло: меньше не получилось"},
		{"a PNG, a size of one's own is out of reach", toPNG, toolsbot.Result{File: toolsbot.File{Data: half}, InBytes: 6 << 20, Missed: true},
			"<b>Готово</b>\nPNG · 512\u00a0КБ · было 6,0\u00a0МБ\nДо 300\u00a0КБ сжать не вышло: меньше не получилось"},
		{"to JPG", action{op: toolsbot.OpWebPJPG}, toolsbot.Result{File: toolsbot.File{Data: half}, InBytes: 1 << 10}, "<b>Готово</b>\nJPG · 512\u00a0КБ · было 1\u00a0КБ"},
		{"a PDF", action{op: toolsbot.OpPDFMerge}, toolsbot.Result{File: toolsbot.File{Data: half, Pages: 2}, InBytes: 1}, "<b>Готово</b>\nPDF · 2\u00a0стр. · 512\u00a0КБ"},
		{"a PDF from a signed one", action{op: toolsbot.OpPDFRotate}, toolsbot.Result{File: toolsbot.File{Data: half, Pages: 1, SignatureLost: true}, InBytes: 1},
			"<b>Готово</b>\nPDF · 1\u00a0стр. · 512\u00a0КБ\nЭлектронная подпись или метка времени исходного файла в этом PDF не действует, оригинал остался в чате"},
		{"cleaned", clean, toolsbot.Result{File: toolsbot.File{Data: half}, Found: toolsbot.Found{FileInfo: gps}, Left: convert.FileInfo{Type: convert.FileJPEG}},
			"<b>Готово</b>\nJPG · 512\u00a0КБ\nЭто очищенная копия, оригинал остался в чате\nУбрал 2\u00a0поля\n" +
				"Проверил копию — не нашёл: EXIF (кроме ориентации), XMP, IPTC и комментарий. Может остаться: ориентация и цветовой профиль."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { require.Equal(t, tt.want, caption(tt.a, tt.res)) })
	}
}

func TestFailureText(t *testing.T) {
	const (
		compress = toolsbot.OpCompress
		rotate   = toolsbot.OpPDFRotate
		merge    = toolsbot.OpPDFMerge
		clean    = toolsbot.OpFileClean
	)
	tests := []struct {
		err   error
		op    toolsbot.Operation
		files int
		want  string
		limit int // to compress to, 2 MB if it is not set
	}{
		{err: &admission.RateError{RetryAfter: 9*time.Second + 1}, op: compress, files: 1, want: "Слишком много обработок подряд. Подожди 10\u00a0секунд и попробуй ещё раз."},
		{err: admission.ErrUserBusy, op: compress, files: 1, want: textUserBusy},
		{err: admission.ErrBusy, op: compress, files: 1, want: textBusy},
		{err: toolsbot.ErrNotSent, op: compress, files: 1, want: textNotSent},
		{err: toolsbot.ErrTimeout, op: compress, files: 1, want: textTimeout},
		{err: toolsbot.ErrFileTooLarge, op: compress, files: 1, want: "Файл больше 20\u00a0МБ, такие Telegram мне не отдаёт. Пришли файл поменьше."},
		{err: toolsbot.ErrFileTooLarge, op: merge, files: 2, want: "Файлы вместе больше 20\u00a0МБ, в один PDF не поместятся. Отмени и пришли меньше файлов."},
		{err: toolsbot.ErrDownload, op: compress, files: 1, want: textDownloadFailed},
		{err: toolsbot.ErrUnsupported, op: compress, files: 1, want: textUnreadable},
		{err: toolsbot.ErrUnsupported, op: toolsbot.OpPhotoPDF, files: 2, want: textUnreadableOne},
		{err: toolsbot.ErrImageTooLarge, op: compress, files: 1, want: "Слишком большая картинка: беру до 25\u00a0мегапикселей. Пришли поменьше."},
		{err: toolsbot.ErrResultTooLarge, op: compress, files: 1, want: textResultTooLarge},
		{err: toolsbot.ErrNoGain, op: compress, files: 1, want: "Сжимать нечего: картинка уже меньше 2\u00a0МБ или после сжатия меньше не станет."},
		{err: toolsbot.ErrNoGain, op: compress, files: 1, limit: 300 << 10, want: "Сжимать нечего: картинка уже меньше 300\u00a0КБ или после сжатия меньше не станет."},
		{err: errors.New("anything else"), op: compress, files: 1, want: textFailed},

		{err: toolsbot.ErrUnreadable, op: rotate, files: 1, want: textUnreadablePDF},
		{err: toolsbot.ErrUnreadable, op: merge, files: 2, want: textUnreadablePDFOne},
		{err: toolsbot.ErrRestricted, op: merge, files: 2, want: textRestrictedPDFOne},
		{err: toolsbot.ErrTooManyPages, op: rotate, files: 1, want: "В PDF слишком много страниц: обрабатываю до 500\u00a0страниц. Пришли PDF поменьше."},
		{err: toolsbot.ErrTooManyPages, op: merge, files: 2, want: "Вместе слишком много страниц: в один PDF помещается до 500\u00a0страниц. Отмени и пришли меньше PDF."},
		{err: errors.New("anything else"), op: merge, files: 2, want: textFailed},

		{err: toolsbot.ErrUnsupported, op: clean, files: 1, want: textUnsupportedInside},
		{err: toolsbot.ErrUnreadable, op: clean, files: 1, want: textUnreadableFile},
		{err: toolsbot.ErrTooManyPages, op: clean, files: 1, want: "В PDF слишком много страниц: обрабатываю до 500\u00a0страниц. Пришли PDF поменьше."},
		{err: toolsbot.ErrEncrypted, op: clean, files: 1, want: textEncrypted},
		{err: toolsbot.ErrNothingToClean, op: clean, files: 1, want: textNothingToClean},
		{err: toolsbot.ErrOwnerPassword, op: clean, files: 1, want: textOwnerPassword},
		{err: toolsbot.ErrSigned, op: clean, files: 1, want: textSigned},
		{err: toolsbot.ErrCleanFailed, op: clean, files: 1, want: textCleanFailed},
		{err: toolsbot.ErrStillDirty, op: clean, files: 1, want: textStillDirty},
		{err: toolsbot.ErrVerifyFailed, op: clean, files: 1, want: textVerifyFailed},
		{err: errors.New("anything else"), op: toolsbot.OpFileInfo, files: 1, want: textFailed},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%s/%v/%d", tt.op, tt.err, tt.files), func(t *testing.T) {
			job := task{draft: draft{files: make([]source, tt.files)}, action: action{op: tt.op, maxBytes: cmp.Or(tt.limit, 2<<20)}}
			require.Equal(t, tt.want, failureText(job, fmt.Errorf("wrapped: %w", tt.err)))
		})
	}
}

// A caption holds 1024 characters: the longest there is, of a cleaned file, fits.
func TestCaption_fits(t *testing.T) {
	// A field of each thing a sensitive one can give away.
	kinds := []struct {
		group convert.Group
		key   string
	}{
		{convert.GroupLocation, "exif:GPSLatitude"}, {convert.GroupLocation, "exif:GPSImgDirection"},
		{convert.GroupAuthor, "exif:Artist"}, {convert.GroupAuthor, "exif:OwnerName"},
		{convert.GroupDevice, "exif:Model"}, {convert.GroupDevice, "exif:BodySerialNumber"},
		{convert.GroupDevice, "exif:HostComputer"}, {convert.GroupDocument, "app:Template"},
	}
	types := []convert.FileType{
		convert.FileJPEG, convert.FilePNG, convert.FileWebP, convert.FileHEIC,
		convert.FilePDF, convert.FileDOCX, convert.FileXLSX, convert.FilePPTX,
	}
	tags := regexp.MustCompile(`</?b>`)
	longest := 0
	for _, typ := range types {
		for _, a := range kinds {
			for _, b := range kinds {
				for _, c := range kinds {
					before := convert.FileInfo{Type: typ}
					for _, k := range append(kinds[:0:0], a, b, c) {
						fields := slices.Repeat([]convert.Field{{Key: k.key, Sensitive: true}}, 400)
						before.Groups = append(before.Groups, convert.GroupFields{Group: k.group, Fields: fields})
					}
					res := toolsbot.Result{
						File:  toolsbot.File{Data: make([]byte, 19<<20), Pages: 500},
						Found: toolsbot.Found{FileInfo: before}, Left: convert.FileInfo{Type: typ},
					}

					shown := html.UnescapeString(tags.ReplaceAllString(caption(action{op: toolsbot.OpFileClean}, res), ""))

					longest = max(longest, len(utf16.Encode([]rune(shown))))
				}
			}
		}
	}
	require.LessOrEqual(t, longest, 1024)
}
