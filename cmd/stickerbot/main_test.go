package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRun_dispatch(t *testing.T) {
	t.Setenv("BOT", "stickerbot")
	t.Setenv("TELEGRAM_TOKEN", "")
	t.Setenv("FEEDBACK_CHAT_ID", "")
	t.Setenv("STICKER_ADMIN_TG_ID", "")
	t.Setenv("STICKER_MOSAIC_MESSAGE", "")
	t.Setenv("STICKER_MOSAIC_SALES", "")
	t.Setenv("APP_ENV", "prod")
	t.Setenv("MEDIA_SLOTS", "invalid")
	t.Setenv("LOG_LEVEL", "invalid")
	tests := []struct {
		name      string
		args      []string
		wantError string
	}{
		{"runtime validates bot config", nil, "MEDIA_SLOTS"},
		{"migrate validates database config only", []string{"migrate"}, "LOG_LEVEL"},
		{"invalid command rejected before config", []string{"other"}, "usage:"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.ErrorContains(t, run(tt.args), tt.wantError)
		})
	}
}
