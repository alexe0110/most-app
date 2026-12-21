package config

import (
	"maps"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoad(t *testing.T) {
	// valid is the minimal set of env vars that passes validation; cases extend
	// or override it.
	valid := map[string]string{
		"TELEGRAM_TOKEN":       "t",
		"GOOGLE_CLIENT_ID":     "gid",
		"GOOGLE_CLIENT_SECRET": "gsecret",
		"TOKEN_ENC_KEY":        "key",
	}
	with := func(extra map[string]string) map[string]string {
		env := maps.Clone(valid)
		maps.Copy(env, extra)
		return env
	}

	tests := []struct {
		name    string
		env     map[string]string
		want    Config
		wantErr string
	}{
		{
			name: "defaults",
			env:  valid,
			want: Config{
				MigrateOnStart: true,
				Env:            "dev", LogLevel: "info", HTTPAddr: ":8080",
				MediaSlots:    1,
				DatabaseURL:   "postgres://most:most@localhost:5432/most?sslmode=disable",
				TelegramToken: "t", TelegramMode: "polling",
				PublicURL:          "http://localhost:8080",
				GoogleClientID:     "gid",
				GoogleClientSecret: "gsecret",
				TokenEncKey:        "key",
				DriveRootFolder:    "Most Docs",
			},
		},
		{
			name: "custom values",
			env: map[string]string{
				"APP_ENV": "prod", "LOG_LEVEL": "debug", "PORT": "3000", "MIGRATE_ON_START": "false",
				"DATABASE_URL":   "postgres://u:p@db:5432/x",
				"TELEGRAM_TOKEN": "tok", "TELEGRAM_MODE": "webhook",
				"TELEGRAM_WEBHOOK_SECRET": "sec", "TELEGRAM_BOT_USERNAME": "most_files_bot",
				"PUBLIC_URL":       "https://most.example",
				"GOOGLE_CLIENT_ID": "gid", "GOOGLE_CLIENT_SECRET": "gsecret", "TOKEN_ENC_KEY": "key",
				"DRIVE_ROOT_FOLDER": "Most Docs Test",
				"FEEDBACK_CHAT_ID":  "-1001234567890",
			},
			want: Config{
				MigrateOnStart: false,
				Env:            "prod", LogLevel: "debug", HTTPAddr: ":3000", MediaSlots: 1,
				DatabaseURL:   "postgres://u:p@db:5432/x",
				TelegramToken: "tok", TelegramMode: "webhook",
				TelegramWebhookSecret: "sec", TelegramBotUsername: "most_files_bot",
				PublicURL:          "https://most.example",
				GoogleClientID:     "gid",
				GoogleClientSecret: "gsecret",
				TokenEncKey:        "key",
				DriveRootFolder:    "Most Docs Test",
				FeedbackChatID:     -1001234567890,
			},
		},
		{
			name: "empty drive root folder falls back to default",
			env: map[string]string{
				"TELEGRAM_TOKEN": "t", "GOOGLE_CLIENT_ID": "gid", "GOOGLE_CLIENT_SECRET": "gsecret",
				"TOKEN_ENC_KEY": "key", "DRIVE_ROOT_FOLDER": "",
			},
			want: Config{
				MigrateOnStart: true,
				Env:            "dev", LogLevel: "info", HTTPAddr: ":8080",
				MediaSlots:    1,
				DatabaseURL:   "postgres://most:most@localhost:5432/most?sslmode=disable",
				TelegramToken: "t", TelegramMode: "polling",
				PublicURL:          "http://localhost:8080",
				GoogleClientID:     "gid",
				GoogleClientSecret: "gsecret",
				TokenEncKey:        "key",
				DriveRootFolder:    "Most Docs",
			},
		},
		{name: "invalid migration flag", env: with(map[string]string{"MIGRATE_ON_START": "maybe"}), wantErr: "MIGRATE_ON_START"},
		{
			name: "yandex enabled",
			env:  with(map[string]string{"YANDEX_CLIENT_ID": "yid", "YANDEX_CLIENT_SECRET": "ysecret"}),
			want: Config{
				MigrateOnStart: true,
				Env:            "dev", LogLevel: "info", HTTPAddr: ":8080",
				MediaSlots:    1,
				DatabaseURL:   "postgres://most:most@localhost:5432/most?sslmode=disable",
				TelegramToken: "t", TelegramMode: "polling",
				PublicURL:          "http://localhost:8080",
				GoogleClientID:     "gid",
				GoogleClientSecret: "gsecret",
				TokenEncKey:        "key",
				DriveRootFolder:    "Most Docs",
				YandexClientID:     "yid",
				YandexClientSecret: "ysecret",
			},
		},
		{
			name: "advisory intake guard",
			env:  with(map[string]string{"INTAKE_GUARD": "advisory"}),
			want: Config{
				MigrateOnStart: true,
				Env:            "dev", LogLevel: "info", HTTPAddr: ":8080",
				MediaSlots:    1,
				IntakeGuard:   true,
				DatabaseURL:   "postgres://most:most@localhost:5432/most?sslmode=disable",
				TelegramToken: "t", TelegramMode: "polling",
				PublicURL:          "http://localhost:8080",
				GoogleClientID:     "gid",
				GoogleClientSecret: "gsecret",
				TokenEncKey:        "key",
				DriveRootFolder:    "Most Docs",
			},
		},
		{
			name:    "unknown intake guard",
			env:     with(map[string]string{"INTAKE_GUARD": "on"}),
			wantErr: "INTAKE_GUARD",
		},
		{
			name:    "yandex client id without secret",
			env:     with(map[string]string{"YANDEX_CLIENT_ID": "yid"}),
			wantErr: "YANDEX_CLIENT_ID, YANDEX_CLIENT_SECRET",
		},
		{
			name:    "yandex client secret without id",
			env:     with(map[string]string{"YANDEX_CLIENT_SECRET": "ysecret"}),
			wantErr: "YANDEX_CLIENT_ID, YANDEX_CLIENT_SECRET",
		},
		{
			name:    "feedback chat id is not a number",
			env:     map[string]string{"FEEDBACK_CHAT_ID": "me"},
			wantErr: "FEEDBACK_CHAT_ID: not a number",
		},
		{
			name:    "unknown env",
			env:     map[string]string{"APP_ENV": "stage"},
			wantErr: "APP_ENV",
		},
		{
			name:    "unknown log level",
			env:     map[string]string{"LOG_LEVEL": "trace"},
			wantErr: "LOG_LEVEL",
		},
		{
			name:    "missing telegram token",
			env:     map[string]string{},
			wantErr: "TELEGRAM_TOKEN",
		},
		{
			name:    "unknown telegram mode",
			env:     map[string]string{"TELEGRAM_TOKEN": "t", "TELEGRAM_MODE": "bogus"},
			wantErr: "TELEGRAM_MODE",
		},
		{
			name:    "webhook without secret",
			env:     map[string]string{"TELEGRAM_TOKEN": "t", "TELEGRAM_MODE": "webhook"},
			wantErr: "TELEGRAM_WEBHOOK_SECRET",
		},
		{
			name:    "prod without public url",
			env:     map[string]string{"APP_ENV": "prod", "TELEGRAM_TOKEN": "t"},
			wantErr: "PUBLIC_URL",
		},
		{
			name:    "missing google client id",
			env:     map[string]string{"TELEGRAM_TOKEN": "t"},
			wantErr: "GOOGLE_CLIENT_ID",
		},
		{
			name:    "missing google client secret",
			env:     map[string]string{"TELEGRAM_TOKEN": "t", "GOOGLE_CLIENT_ID": "gid"},
			wantErr: "GOOGLE_CLIENT_SECRET",
		},
		{
			name: "missing token enc key",
			env: map[string]string{
				"TELEGRAM_TOKEN": "t", "GOOGLE_CLIENT_ID": "gid", "GOOGLE_CLIENT_SECRET": "gsecret",
			},
			wantErr: "TOKEN_ENC_KEY",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, k := range []string{
				"MIGRATE_ON_START", "MEDIA_SLOTS", "INTAKE_GUARD", "APP_ENV", "LOG_LEVEL", "PORT", "DATABASE_URL",
				"TELEGRAM_TOKEN", "TELEGRAM_MODE", "TELEGRAM_WEBHOOK_SECRET", "TELEGRAM_BOT_USERNAME",
				"PUBLIC_URL", "GOOGLE_CLIENT_ID", "GOOGLE_CLIENT_SECRET", "TOKEN_ENC_KEY",
				"DRIVE_ROOT_FOLDER", "YANDEX_CLIENT_ID", "YANDEX_CLIENT_SECRET",
			} {
				t.Setenv(k, "")
			}
			for k, v := range tt.env {
				t.Setenv(k, v)
			}

			got, err := Load()

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
			require.Equal(t, tt.want.YandexClientID != "", got.YandexEnabled(), "Yandex is on only with its credentials")
		})
	}
}
