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
				MediaSlots:  1,
				ProcessRole: "all", CloudWorkers: 1, CloudWorkersPerOwner: 1,
				DatabaseURL:   "postgres://most:most@localhost:5432/most?sslmode=disable",
				TelegramToken: "t", TelegramMode: "polling",
				PublicURL:          "http://localhost:8080",
				GoogleClientID:     "gid",
				GoogleClientSecret: "gsecret",
				TokenEncKey:        "key",
				DriveRootFolder:    "Most Docs",
				CustomEmoji:        true,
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
				"PROCESS_ROLE":      "worker", "CLOUD_WORKERS": "4", "CLOUD_WORKERS_PER_OWNER": "2",
				"CUSTOM_EMOJI": "false", "TOOLS_BOT_USERNAME": "@Most_Tools_bot",
			},
			want: Config{
				MigrateOnStart: false,
				Env:            "prod", LogLevel: "debug", HTTPAddr: ":3000", MediaSlots: 1,
				ProcessRole: "worker", CloudWorkers: 4, CloudWorkersPerOwner: 2,
				DatabaseURL:   "postgres://u:p@db:5432/x",
				TelegramToken: "tok", TelegramMode: "webhook",
				TelegramWebhookSecret: "sec", TelegramBotUsername: "most_files_bot",
				PublicURL:          "https://most.example",
				GoogleClientID:     "gid",
				GoogleClientSecret: "gsecret",
				TokenEncKey:        "key",
				DriveRootFolder:    "Most Docs Test",
				FeedbackChatID:     -1001234567890,
				ToolsBotUsername:   "Most_Tools_bot",
			},
		},
		{
			name: "worker does not migrate by default",
			env:  with(map[string]string{"PROCESS_ROLE": "worker"}),
			want: Config{
				MigrateOnStart: false,
				Env:            "dev", LogLevel: "info", HTTPAddr: ":8080",
				MediaSlots:  1,
				ProcessRole: "worker", CloudWorkers: 1, CloudWorkersPerOwner: 1,
				DatabaseURL:   "postgres://most:most@localhost:5432/most?sslmode=disable",
				TelegramToken: "t", TelegramMode: "polling",
				PublicURL:          "http://localhost:8080",
				GoogleClientID:     "gid",
				GoogleClientSecret: "gsecret",
				TokenEncKey:        "key",
				DriveRootFolder:    "Most Docs",
				CustomEmoji:        true,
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
				MediaSlots:  1,
				ProcessRole: "all", CloudWorkers: 1, CloudWorkersPerOwner: 1,
				DatabaseURL:   "postgres://most:most@localhost:5432/most?sslmode=disable",
				TelegramToken: "t", TelegramMode: "polling",
				PublicURL:          "http://localhost:8080",
				GoogleClientID:     "gid",
				GoogleClientSecret: "gsecret",
				TokenEncKey:        "key",
				DriveRootFolder:    "Most Docs",
				CustomEmoji:        true,
			},
		},
		{name: "invalid migration flag", env: with(map[string]string{"MIGRATE_ON_START": "maybe"}), wantErr: "MIGRATE_ON_START"},
		{name: "invalid custom emoji switch", env: with(map[string]string{"CUSTOM_EMOJI": "off"}), wantErr: "CUSTOM_EMOJI: not true or false"},
		{name: "unknown process role", env: with(map[string]string{"PROCESS_ROLE": "intake"}), wantErr: "PROCESS_ROLE: unknown value"},
		{name: "worker must not migrate", env: with(map[string]string{"PROCESS_ROLE": "worker", "MIGRATE_ON_START": "true"}), wantErr: "MIGRATE_ON_START: must be false when PROCESS_ROLE=worker"},
		{name: "no cloud workers", env: with(map[string]string{"CLOUD_WORKERS": "0"}), wantErr: "CLOUD_WORKERS: must be 1..4"},
		{name: "too many cloud workers", env: with(map[string]string{"CLOUD_WORKERS": "5"}), wantErr: "CLOUD_WORKERS: must be 1..4"},
		{name: "cloud workers not a number", env: with(map[string]string{"CLOUD_WORKERS": "two"}), wantErr: "CLOUD_WORKERS: must be 1..4"},
		{name: "no cloud workers per owner", env: with(map[string]string{"CLOUD_WORKERS_PER_OWNER": "0"}), wantErr: "CLOUD_WORKERS_PER_OWNER: must be 1..4"},
		{name: "negative cloud workers", env: with(map[string]string{"CLOUD_WORKERS": "-1"}), wantErr: "CLOUD_WORKERS: must be 1..4"},
		{name: "fractional cloud workers", env: with(map[string]string{"CLOUD_WORKERS": "1.5"}), wantErr: "CLOUD_WORKERS: must be 1..4"},
		{name: "padded cloud workers", env: with(map[string]string{"CLOUD_WORKERS": " 2"}), wantErr: "CLOUD_WORKERS: must be 1..4"},
		{name: "too many cloud workers per owner", env: with(map[string]string{"CLOUD_WORKERS": "4", "CLOUD_WORKERS_PER_OWNER": "5"}), wantErr: "CLOUD_WORKERS_PER_OWNER: must be 1..4"},
		{name: "cloud workers per owner not a number", env: with(map[string]string{"CLOUD_WORKERS_PER_OWNER": "x"}), wantErr: "CLOUD_WORKERS_PER_OWNER: must be 1..4"},
		{name: "negative cloud workers per owner", env: with(map[string]string{"CLOUD_WORKERS_PER_OWNER": "-2"}), wantErr: "CLOUD_WORKERS_PER_OWNER: must be 1..4"},
		{name: "role is case sensitive", env: with(map[string]string{"PROCESS_ROLE": "Worker"}), wantErr: "PROCESS_ROLE: unknown value"},
		{
			name:    "default per owner exceeds one worker",
			env:     with(map[string]string{"CLOUD_WORKERS": "1", "CLOUD_WORKERS_PER_OWNER": "2"}),
			wantErr: "CLOUD_WORKERS_PER_OWNER: must not exceed CLOUD_WORKERS",
		},
		{
			name: "per owner may equal workers at the upper bound",
			env:  with(map[string]string{"CLOUD_WORKERS": "4", "CLOUD_WORKERS_PER_OWNER": "4"}),
			want: Config{
				MigrateOnStart: true,
				Env:            "dev", LogLevel: "info", HTTPAddr: ":8080",
				MediaSlots:  1,
				ProcessRole: "all", CloudWorkers: 4, CloudWorkersPerOwner: 4,
				DatabaseURL:   "postgres://most:most@localhost:5432/most?sslmode=disable",
				TelegramToken: "t", TelegramMode: "polling",
				PublicURL:          "http://localhost:8080",
				GoogleClientID:     "gid",
				GoogleClientSecret: "gsecret",
				TokenEncKey:        "key",
				DriveRootFolder:    "Most Docs",
				CustomEmoji:        true,
			},
		},
		{
			name:    "worker with a migration flag spelled as one",
			env:     with(map[string]string{"PROCESS_ROLE": "worker", "MIGRATE_ON_START": "1"}),
			wantErr: "MIGRATE_ON_START",
		},
		{
			name:    "more per owner than workers",
			env:     with(map[string]string{"CLOUD_WORKERS": "2", "CLOUD_WORKERS_PER_OWNER": "3"}),
			wantErr: "CLOUD_WORKERS_PER_OWNER: must not exceed CLOUD_WORKERS",
		},
		{
			name: "yandex enabled",
			env:  with(map[string]string{"YANDEX_CLIENT_ID": "yid", "YANDEX_CLIENT_SECRET": "ysecret"}),
			want: Config{
				MigrateOnStart: true,
				Env:            "dev", LogLevel: "info", HTTPAddr: ":8080",
				MediaSlots:  1,
				ProcessRole: "all", CloudWorkers: 1, CloudWorkersPerOwner: 1,
				DatabaseURL:   "postgres://most:most@localhost:5432/most?sslmode=disable",
				TelegramToken: "t", TelegramMode: "polling",
				PublicURL:          "http://localhost:8080",
				GoogleClientID:     "gid",
				GoogleClientSecret: "gsecret",
				TokenEncKey:        "key",
				DriveRootFolder:    "Most Docs",
				CustomEmoji:        true,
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
				MediaSlots:  1,
				ProcessRole: "all", CloudWorkers: 1, CloudWorkersPerOwner: 1,
				IntakeGuard:   true,
				DatabaseURL:   "postgres://most:most@localhost:5432/most?sslmode=disable",
				TelegramToken: "t", TelegramMode: "polling",
				PublicURL:          "http://localhost:8080",
				GoogleClientID:     "gid",
				GoogleClientSecret: "gsecret",
				TokenEncKey:        "key",
				DriveRootFolder:    "Most Docs",
				CustomEmoji:        true,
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
			name:    "prod webhook without public url",
			env:     map[string]string{"APP_ENV": "prod", "TELEGRAM_TOKEN": "t", "TELEGRAM_MODE": "webhook", "TELEGRAM_WEBHOOK_SECRET": "sec"},
			wantErr: "PUBLIC_URL: required in prod",
		},
		{
			name:    "webhook secret is checked before public url",
			env:     map[string]string{"APP_ENV": "prod", "TELEGRAM_TOKEN": "t", "TELEGRAM_MODE": "webhook"},
			wantErr: "TELEGRAM_WEBHOOK_SECRET",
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
		{name: "a bad username of the other bot", env: with(map[string]string{"TOOLS_BOT_USERNAME": "most tools"}), wantErr: "TOOLS_BOT_USERNAME: \"most tools\" is not a Telegram username"},
		{
			name:    "the other bot is this one",
			env:     with(map[string]string{"TELEGRAM_BOT_USERNAME": "@most_files_bot", "TOOLS_BOT_USERNAME": "Most_Files_bot"}),
			wantErr: "TOOLS_BOT_USERNAME: \"Most_Files_bot\" is this bot itself",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, k := range []string{
				"MIGRATE_ON_START", "MEDIA_SLOTS", "INTAKE_GUARD", "PROCESS_ROLE", "CLOUD_WORKERS", "CLOUD_WORKERS_PER_OWNER", "APP_ENV", "LOG_LEVEL", "PORT", "DATABASE_URL",
				"TELEGRAM_TOKEN", "TELEGRAM_MODE", "TELEGRAM_WEBHOOK_SECRET", "TELEGRAM_BOT_USERNAME", "TOOLS_BOT_USERNAME",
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
