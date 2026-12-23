package telegram

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The wait is never shorter than what Telegram asked for.
func TestWaitText(t *testing.T) {
	tests := []struct {
		wait time.Duration
		want string
	}{
		{-time.Second, "1\u00a0секунду"},
		{0, "1\u00a0секунду"},
		{time.Millisecond, "1\u00a0секунду"},
		{2 * time.Second, "2\u00a0секунды"},
		{4*time.Second + 1, "5\u00a0секунд"},
		{11 * time.Second, "11\u00a0секунд"},
		{21 * time.Second, "21\u00a0секунду"},
		{59 * time.Second, "59\u00a0секунд"},
		{59*time.Second + 1, "1\u00a0минуту"},
		{time.Minute, "1\u00a0минуту"},
		{61 * time.Second, "2\u00a0минуты"},
		{5 * time.Minute, "5\u00a0минут"},
		{20*time.Minute + time.Second, "21\u00a0минуту"},
		{59 * time.Minute, "59\u00a0минут"},
		{59*time.Minute + time.Second, "1\u00a0час"},
		{time.Hour, "1\u00a0час"},
		{time.Hour + time.Second, "2\u00a0часа"},
		{28000 * time.Second, "8\u00a0часов"},
		{25 * time.Hour, "25\u00a0часов"},
	}
	for _, tt := range tests {
		require.Equal(t, tt.want, waitText(tt.wait), tt.wait)
	}
}

// A limit reads right whatever its constant becomes.
func TestLimits(t *testing.T) {
	for chars, want := range map[int]string{
		1: "1\u00a0символа", 2: "2\u00a0символов", 11: "11\u00a0символов", 45: "45\u00a0символов", 61: "61\u00a0символа", 64: "64\u00a0символов",
	} {
		require.Equal(t, want, titleLimit(chars))
	}
	for n, want := range map[time.Duration]string{1: "1\u00a0день", 3: "3\u00a0дня", 30: "30\u00a0дней"} {
		require.Equal(t, want, days(n*24*time.Hour))
	}
	require.Equal(t, "20\u00a0МБ", megabytes(20<<20))
}
