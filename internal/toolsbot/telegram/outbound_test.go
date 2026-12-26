package telegram_test

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// Sizes Telegram did not declare are checked by the download, all files together.
func TestDownload_totalBytes(t *testing.T) {
	tests := []struct {
		name    string
		sizes   []int
		outcome string // the bytes are no picture: "unsupported" is past the limit
		want    string
	}{
		{"one file at the limit", []int{20 * mb}, "unsupported", "Не смог прочитать картинку"},
		{"one file over it", []int{20*mb + 1}, "too_large", "Файл больше 20\u00a0МБ"},
		{"two at the limit", []int{10 * mb, 10 * mb}, "unsupported", "PDF не собрал"},
		{"two over it", []int{10 * mb, 10*mb + 1}, "too_large", "Файлы вместе больше 20\u00a0МБ"},
		{"nothing left for the second", []int{20 * mb, 1}, "too_large", "Файлы вместе больше 20\u00a0МБ"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, photosOn()...)
			for i, size := range tt.sizes {
				e.send(e.file(i+1, "a.png", "image/png", make([]byte, size), 0))
			}

			e.send(e.press(e.last(), map[bool]string{false: "PDF", true: "Собрать PDF"}[len(tt.sizes) > 1]))

			require.Equal(t, []string{tt.outcome}, e.outcomes())
			require.Contains(t, e.live().text, tt.want)
		})
	}
}
