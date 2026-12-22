package stickerbot_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

func TestParseEmoji(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		in   string
		want []string
		err  bool
	}{
		{"one", "😀", []string{"😀"}, false},
		{"several", "😀🔥 ❤️", []string{"😀", "🔥", "❤️"}, false},
		{"skin tone", "👍🏽", []string{"👍🏽"}, false},
		{"zwj family", "👨‍👩‍👧", []string{"👨‍👩‍👧"}, false},
		{"flag", "🇰🇿🇷🇺", []string{"🇰🇿", "🇷🇺"}, false},
		{"keycap", "1️⃣", []string{"1️⃣"}, false},
		{"special", "‼️ ⁉️ 〰️ 〽️ ℹ️", []string{"‼️", "⁉️", "〰️", "〽️", "ℹ️"}, false},
		{"text", "привет", nil, true},
		{"mixed", "😀 ok", nil, true},
		{"digit", "1", nil, true},
		{"empty", "  ", nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := stickerbot.ParseEmoji(tt.in)
			if tt.err {
				require.ErrorIs(t, err, stickerbot.ErrBadEmoji)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestParseEmojiTooMany(t *testing.T) {
	t.Parallel()
	in := ""
	for range stickerbot.MaxEmoji + 1 {
		in += "😀"
	}
	_, err := stickerbot.ParseEmoji(in)
	require.ErrorIs(t, err, stickerbot.ErrBadEmoji)
}

func TestCleanTitle(t *testing.T) {
	t.Parallel()
	got, err := stickerbot.CleanTitle("  Мои   коты \n")
	require.NoError(t, err)
	require.Equal(t, "Мои коты", got)
	_, err = stickerbot.CleanTitle(" ")
	require.ErrorIs(t, err, stickerbot.ErrBadTitle)
	long := make([]rune, stickerbot.MaxTitleLen+1)
	for i := range long {
		long[i] = 'я'
	}
	_, err = stickerbot.CleanTitle(string(long))
	require.ErrorIs(t, err, stickerbot.ErrBadTitle)
}
