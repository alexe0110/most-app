package config

import (
	"maps"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoadTools(t *testing.T) {
	valid := map[string]string{
		"APP_ENV": "dev", "TELEGRAM_TOKEN": "t", "TELEGRAM_BOT_USERNAME": "most_tools_dev_bot", "TOOLS_SUPPORT": "support@example.com",
	}
	defaults := Tools{
		Env: "dev", LogLevel: "info", HTTPAddr: ":8080",
		TelegramToken: "t", TelegramMode: "polling", TelegramBotUsername: "most_tools_dev_bot", Support: "support@example.com", MediaSlots: 1, CustomEmoji: true,
	}
	tests := []struct {
		name    string
		extra   map[string]string
		want    Tools
		wantErr string
	}{
		{name: "defaults", want: defaults},
		{
			name: "webhook in prod",
			extra: map[string]string{
				"APP_ENV": "prod", "LOG_LEVEL": "debug", "PORT": "3000", "TELEGRAM_MODE": "webhook",
				"TELEGRAM_WEBHOOK_SECRET": "sec", "PUBLIC_URL": "https://tools.example", "TELEGRAM_BOT_USERNAME": "@most_tools_bot",
			},
			want: Tools{
				Env: "prod", LogLevel: "debug", HTTPAddr: ":3000",
				TelegramToken: "t", TelegramMode: "webhook", TelegramWebhookSecret: "sec", TelegramBotUsername: "@most_tools_bot",
				PublicURL: "https://tools.example", Support: "support@example.com", MediaSlots: 1, CustomEmoji: true,
			},
		},
		{
			name:  "operations and the way to the other bot on, custom emoji off",
			extra: map[string]string{"TOOLS_OPERATIONS": "photo_pdf, compress", "MEDIA_SLOTS": "2", "FILES_BOT_USERNAME": "@most_files_dev_bot", "CUSTOM_EMOJI": "false"},
			want: Tools{
				Env: "dev", LogLevel: "info", HTTPAddr: ":8080",
				TelegramToken: "t", TelegramMode: "polling", TelegramBotUsername: "most_tools_dev_bot", Support: "support@example.com",
				Operations: "photo_pdf, compress", MediaSlots: 2, FilesBotUsername: "most_files_dev_bot",
			},
		},
		{name: "invalid custom emoji switch", extra: map[string]string{"CUSTOM_EMOJI": "off"}, wantErr: "CUSTOM_EMOJI: not true or false"},
		{name: "too many slots", extra: map[string]string{"MEDIA_SLOTS": "99"}, wantErr: "MEDIA_SLOTS"},
		{
			name:  "settings of the other bots change nothing, not even bad ones",
			extra: map[string]string{"DATABASE_URL": "not a url", "MIGRATE_ON_START": "maybe", "INTAKE_GUARD": "on", "FEEDBACK_CHAT_ID": "me", "PROCESS_ROLE": "nobody"},
			want:  defaults,
		},
		{name: "no environment", extra: map[string]string{"APP_ENV": ""}, wantErr: "APP_ENV: must not be empty"},
		{name: "unknown environment", extra: map[string]string{"APP_ENV": "stage"}, wantErr: "APP_ENV: unknown value"},
		{name: "unknown log level", extra: map[string]string{"LOG_LEVEL": "trace"}, wantErr: "LOG_LEVEL: unknown value"},
		{name: "no token", extra: map[string]string{"TELEGRAM_TOKEN": ""}, wantErr: "TELEGRAM_TOKEN: must not be empty"},
		{name: "unknown mode", extra: map[string]string{"TELEGRAM_MODE": "bogus"}, wantErr: "TELEGRAM_MODE: unknown value"},
		{name: "no username", extra: map[string]string{"TELEGRAM_BOT_USERNAME": ""}, wantErr: "TELEGRAM_BOT_USERNAME: must not be empty"},
		{name: "a username of the @ alone", extra: map[string]string{"TELEGRAM_BOT_USERNAME": "@"}, wantErr: "TELEGRAM_BOT_USERNAME: must not be empty"},
		{name: "a bad username of the other bot", extra: map[string]string{"FILES_BOT_USERNAME": "@"}, wantErr: "FILES_BOT_USERNAME: \"@\" is not a Telegram username"},
		{name: "the other bot is this one", extra: map[string]string{"FILES_BOT_USERNAME": "@Most_Tools_dev_bot"}, wantErr: "FILES_BOT_USERNAME: \"Most_Tools_dev_bot\" is this bot itself"},
		{name: "no support contact", extra: map[string]string{"TOOLS_SUPPORT": ""}, wantErr: "TOOLS_SUPPORT: must not be empty"},
		{name: "a support contact of spaces", extra: map[string]string{"TOOLS_SUPPORT": " \n"}, wantErr: "TOOLS_SUPPORT: must not be empty"},
		{
			name:    "webhook without a secret",
			extra:   map[string]string{"TELEGRAM_MODE": "webhook", "PUBLIC_URL": "https://tools.example"},
			wantErr: "TELEGRAM_WEBHOOK_SECRET: required when TELEGRAM_MODE=webhook",
		},
		{
			name:    "webhook without a public url, in dev too",
			extra:   map[string]string{"TELEGRAM_MODE": "webhook", "TELEGRAM_WEBHOOK_SECRET": "sec"},
			wantErr: "PUBLIC_URL: required when TELEGRAM_MODE=webhook",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := map[string]string{
				"LOG_LEVEL": "", "PORT": "", "TELEGRAM_MODE": "", "TELEGRAM_WEBHOOK_SECRET": "", "PUBLIC_URL": "",
				"DATABASE_URL": "", "MIGRATE_ON_START": "", "INTAKE_GUARD": "", "MEDIA_SLOTS": "", "FEEDBACK_CHAT_ID": "", "PROCESS_ROLE": "",
				"TOOLS_OPERATIONS": "", "FILES_BOT_USERNAME": "", "CUSTOM_EMOJI": "",
			}
			maps.Copy(env, valid)
			maps.Copy(env, tt.extra)
			for k, v := range env {
				t.Setenv(k, v)
			}

			got, err := LoadTools()

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}
