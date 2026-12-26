package telegram

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestUnits(t *testing.T) {
	tests := []struct{ got, want string }{
		{pages(1), "1\u00a0страница"},
		{pages(3), "3\u00a0страницы"},
		{pages(11), "11\u00a0страниц"},
		{pages(20), "20\u00a0страниц"},
		{pageLimit(1), "1\u00a0страницы"},
		{pageLimit(20), "20\u00a0страниц"},
		{waitText(0), "1\u00a0секунду"},
		{waitText(time.Millisecond), "1\u00a0секунду"},
		{waitText(2*time.Second + time.Millisecond), "3\u00a0секунды"},
		{waitText(15 * time.Second), "15\u00a0секунд"},
		{waitText(time.Second), "1\u00a0секунду"},
		{waitText(time.Second + time.Nanosecond), "2\u00a0секунды"},
		{waitText(11 * time.Second), "11\u00a0секунд"},
		{waitText(21 * time.Second), "21\u00a0секунду"},
		{minutes(draftTTL), "15\u00a0минут"},
		{megabytes(20 << 20), "20\u00a0МБ"},
		{humanSize(1), "1\u00a0КБ"},
		{humanSize(1<<20 - 1), "1,0\u00a0МБ"},
		{humanSize(812 << 10), "812\u00a0КБ"},
		{humanSize(3_250_000), "3,1\u00a0МБ"},
		{targetList(), "1, 2 или 5\u00a0МБ"},
	}
	for _, tt := range tests {
		require.Equal(t, tt.want, tt.got)
	}
}
