package config

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOtherBot(t *testing.T) {
	long := strings.Repeat("a", 32)
	tests := []struct {
		raw, want string
		bad       bool
	}{
		{raw: "", want: ""},
		{raw: "most_tools_bot", want: "most_tools_bot"},
		{raw: "@Most_Tools_Bot2", want: "Most_Tools_Bot2"},
		{raw: "abcde", want: "abcde"},
		{raw: long, want: long},
		{raw: long + "a", bad: true},
		{raw: "abcd", bad: true},
		{raw: "@", bad: true},
		{raw: "@@most_tools_bot", bad: true},
		{raw: "1most_tools_bot", bad: true},
		{raw: "_most_tools_bot", bad: true},
		{raw: " most_tools_bot", bad: true},
		{raw: "most_tools_bot\n", bad: true},
		{raw: "most-tools-bot", bad: true},
		{raw: "мост_тулс_бот", bad: true},
		{raw: "https://t.me/most_tools_bot", bad: true},
		{raw: "most_tools_bot?start=x", bad: true},
	}
	for _, tt := range tests {
		t.Run(tt.raw, func(t *testing.T) {
			got, err := otherBot("X_BOT_USERNAME", tt.raw)

			require.Equal(t, tt.want, got)
			if tt.bad {
				require.ErrorContains(t, err, "X_BOT_USERNAME")
				return
			}
			require.NoError(t, err)
		})
	}
}

// The bot learns its own name from getMe when it is not configured, so the check
// runs again after that.
func TestConfig_CheckToolsBot(t *testing.T) {
	tests := []struct {
		name, tools, own string
		wantErr          bool
	}{
		{"no other bot", "", "most_files_bot", false},
		{"its own name is not known yet", "most_tools_bot", "", false},
		{"another bot", "most_tools_bot", "most_files_bot", false},
		{"itself", "most_files_bot", "Most_Files_bot", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Config{ToolsBotUsername: tt.tools, TelegramBotUsername: tt.own}.CheckToolsBot()
			require.Equal(t, tt.wantErr, err != nil, "%v", err)
		})
	}
}
