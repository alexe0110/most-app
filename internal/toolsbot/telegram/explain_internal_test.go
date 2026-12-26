package telegram

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

func TestCaption(t *testing.T) {
	a := action{op: toolsbot.OpCompress, maxBytes: 1 << 20}
	half, large := make([]byte, 512<<10), make([]byte, 3<<20/2)
	gps := convert.FileInfo{Type: convert.FileJPEG, Groups: []convert.GroupFields{{Group: convert.GroupLocation, Fields: make([]convert.Field, 2)}}}
	clean := action{op: toolsbot.OpFileClean}
	tests := []struct {
		name string
		a    action
		res  toolsbot.Result
		want string
	}{
		{"compressed", a, toolsbot.Result{File: toolsbot.File{Data: half}, InBytes: 3 << 20}, "Готово: 512\u00a0КБ (было 3,0\u00a0МБ)"},
		{"the size is out of reach", a, toolsbot.Result{File: toolsbot.File{Data: large}, InBytes: 6 << 20, Missed: true},
			"До 1\u00a0МБ сжать не вышло, меньше всего получилось 1,5\u00a0МБ (было 6,0\u00a0МБ)"},
		{"a PDF", action{op: toolsbot.OpPDFMerge}, toolsbot.Result{File: toolsbot.File{Data: half, Pages: 2}, InBytes: 1}, "Готово: 2\u00a0страницы, 512\u00a0КБ"},
		{"cleaned", clean, toolsbot.Result{File: toolsbot.File{Data: half, Pages: 2}, Found: toolsbot.Found{FileInfo: gps}, Left: convert.FileInfo{Type: convert.FileJPEG}},
			"Очищенная копия, 512\u00a0КБ. Оригинал остался в чате\nУбрал 2\u00a0поля\n" +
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
	}{
		{&admission.RateError{RetryAfter: 9*time.Second + 1}, compress, 1, "Слишком много обработок подряд. Подожди 10\u00a0секунд и попробуй ещё раз."},
		{admission.ErrUserBusy, compress, 1, textUserBusy},
		{admission.ErrBusy, compress, 1, textBusy},
		{toolsbot.ErrNotSent, compress, 1, textNotSent},
		{toolsbot.ErrTimeout, compress, 1, textTimeout},
		{toolsbot.ErrFileTooLarge, compress, 1, "Файл больше 20\u00a0МБ, такие Telegram мне не отдаёт. Пришли файл поменьше."},
		{toolsbot.ErrFileTooLarge, merge, 2, "Файлы вместе больше 20\u00a0МБ, в один PDF не поместятся. Отмени и пришли меньше файлов."},
		{toolsbot.ErrDownload, compress, 1, textDownloadFailed},
		{toolsbot.ErrUnsupported, compress, 1, textUnreadable},
		{toolsbot.ErrUnsupported, toolsbot.OpPhotoPDF, 2, textUnreadableOne},
		{toolsbot.ErrImageTooLarge, compress, 1, "Слишком большая картинка: беру до 25\u00a0мегапикселей. Пришли поменьше."},
		{toolsbot.ErrResultTooLarge, compress, 1, textResultTooLarge},
		{toolsbot.ErrNoGain, compress, 1, "Сжимать нечего: картинка уже меньше 2\u00a0МБ или после сжатия меньше не станет."},
		{errors.New("anything else"), compress, 1, textFailed},

		{toolsbot.ErrUnreadable, rotate, 1, textUnreadablePDF},
		{toolsbot.ErrUnreadable, merge, 2, textUnreadablePDFOne},
		{toolsbot.ErrTooManyPages, rotate, 1, "В PDF слишком много страниц: обрабатываю до 500\u00a0страниц. Пришли PDF поменьше."},
		{toolsbot.ErrTooManyPages, merge, 2, "Вместе слишком много страниц: в один PDF помещается до 500\u00a0страниц. Отмени и пришли меньше PDF."},
		{errors.New("anything else"), merge, 2, textFailed},

		{toolsbot.ErrUnsupported, clean, 1, textUnsupportedInside},
		{toolsbot.ErrUnreadable, clean, 1, textUnreadableFile},
		{toolsbot.ErrTooManyPages, clean, 1, "В PDF слишком много страниц: обрабатываю до 500\u00a0страниц. Пришли PDF поменьше."},
		{toolsbot.ErrEncrypted, clean, 1, textEncrypted},
		{toolsbot.ErrNothingToClean, clean, 1, textNothingToClean},
		{toolsbot.ErrOwnerPassword, clean, 1, textOwnerPassword},
		{toolsbot.ErrSigned, clean, 1, textSigned},
		{toolsbot.ErrCleanFailed, clean, 1, textCleanFailed},
		{toolsbot.ErrStillDirty, clean, 1, textStillDirty},
		{toolsbot.ErrVerifyFailed, clean, 1, textVerifyFailed},
		{errors.New("anything else"), toolsbot.OpFileInfo, 1, textFailed},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%s/%v/%d", tt.op, tt.err, tt.files), func(t *testing.T) {
			job := task{draft: draft{files: make([]source, tt.files)}, action: action{op: tt.op, maxBytes: 2 << 20}}
			require.Equal(t, tt.want, failureText(job, fmt.Errorf("wrapped: %w", tt.err)))
		})
	}
}
