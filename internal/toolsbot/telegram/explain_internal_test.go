package telegram

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

func TestCaption(t *testing.T) {
	a := action{op: toolsbot.OpCompress, maxBytes: 1 << 20}
	half, large := make([]byte, 512<<10), make([]byte, 3<<20/2)
	tests := []struct {
		name string
		res  toolsbot.Result
		want string
	}{
		{"compressed", toolsbot.Result{File: toolsbot.File{Data: half}, InBytes: 3 << 20}, "Готово: 512\u00a0КБ (было 3,0\u00a0МБ)"},
		{"the size is out of reach", toolsbot.Result{File: toolsbot.File{Data: large}, InBytes: 6 << 20, Missed: true},
			"До 1\u00a0МБ сжать не вышло, меньше всего получилось 1,5\u00a0МБ (было 6,0\u00a0МБ)"},
		{"a PDF", toolsbot.Result{File: toolsbot.File{Data: half, Pages: 2}, InBytes: 1}, "Готово: 2\u00a0страницы, 512\u00a0КБ"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { require.Equal(t, tt.want, caption(a, tt.res)) })
	}
}

func TestFailureText(t *testing.T) {
	tests := []struct {
		err    error
		images int
		want   string
	}{
		{&admission.RateError{RetryAfter: 9*time.Second + 1}, 1, "Слишком много обработок подряд. Подожди 10\u00a0секунд и попробуй ещё раз."},
		{admission.ErrUserBusy, 1, textUserBusy},
		{admission.ErrBusy, 1, textBusy},
		{toolsbot.ErrNotSent, 1, textNotSent},
		{toolsbot.ErrTimeout, 1, textTimeout},
		{toolsbot.ErrFileTooLarge, 1, "Файл больше 20\u00a0МБ, такие Telegram мне не отдаёт. Пришли файл поменьше."},
		{toolsbot.ErrFileTooLarge, 2, "Фото вместе больше 20\u00a0МБ, в один PDF не поместятся. Отмени и пришли меньше фото."},
		{toolsbot.ErrDownload, 1, textDownloadFailed},
		{toolsbot.ErrUnsupported, 1, textUnreadable},
		{toolsbot.ErrUnsupported, 2, textUnreadableOne},
		{toolsbot.ErrImageTooLarge, 1, "Слишком большая картинка: беру до 25\u00a0мегапикселей. Пришли поменьше."},
		{toolsbot.ErrResultTooLarge, 1, textResultTooLarge},
		{toolsbot.ErrNoGain, 1, "Сжимать нечего: картинка уже меньше 2\u00a0МБ или после сжатия меньше не станет."},
		{errors.New("anything else"), 1, textFailed},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%v/%d", tt.err, tt.images), func(t *testing.T) {
			job := task{draft: draft{images: make([]image, tt.images)}, action: action{op: toolsbot.OpCompress, maxBytes: 2 << 20}}
			require.Equal(t, tt.want, failureText(job, fmt.Errorf("wrapped: %w", tt.err)))
		})
	}
}
