package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoadStickers(t *testing.T) {
	valid := map[string]string{
		"TELEGRAM_TOKEN": "t", "TELEGRAM_BOT_USERNAME": "most_stickers_bot", "STICKER_SUPPORT": "support@example.com",
	}
	tests := []struct {
		name    string
		extra   map[string]string
		want    Stickers
		wantErr string
	}{
		{
			name: "defaults",
			want: Stickers{
				MigrateOnStart: true,
				Env:            "dev", LogLevel: "info", HTTPAddr: ":8080",
				MediaSlots:    1,
				DatabaseURL:   "postgres://most:most@localhost:5432/most?sslmode=disable",
				TelegramToken: "t", TelegramMode: "polling", TelegramBotUsername: "most_stickers_bot",
				PublicURL: "http://localhost:8080", Support: "support@example.com", MosaicMessage: true,
			},
		},
		{
			name: "optional values",
			extra: map[string]string{
				"MIGRATE_ON_START": "false", "STICKER_ADMIN_TG_ID": "42", "STICKER_MOSAIC_MESSAGE": "false", "STICKER_MOSAIC_SALES": "true",
				"FEEDBACK_CHAT_ID": "-1001234567890",
			},
			want: Stickers{
				MigrateOnStart: false,
				Env:            "dev", LogLevel: "info", HTTPAddr: ":8080",
				MediaSlots:    1,
				DatabaseURL:   "postgres://most:most@localhost:5432/most?sslmode=disable",
				TelegramToken: "t", TelegramMode: "polling", TelegramBotUsername: "most_stickers_bot",
				PublicURL: "http://localhost:8080", Support: "support@example.com", AdminTgID: 42,
				FeedbackChatID: -1001234567890, MosaicSales: true,
			},
		},
		{
			name:  "no username: getMe supplies it at startup",
			extra: map[string]string{"TELEGRAM_BOT_USERNAME": ""},
			want: Stickers{
				MigrateOnStart: true,
				Env:            "dev", LogLevel: "info", HTTPAddr: ":8080",
				MediaSlots:    1,
				DatabaseURL:   "postgres://most:most@localhost:5432/most?sslmode=disable",
				TelegramToken: "t", TelegramMode: "polling",
				PublicURL: "http://localhost:8080", Support: "support@example.com", MosaicMessage: true,
			},
		},
		{name: "invalid migration flag", extra: map[string]string{"MIGRATE_ON_START": "maybe"}, wantErr: "MIGRATE_ON_START"},
		{
			name:  "advisory intake guard",
			extra: map[string]string{"INTAKE_GUARD": "advisory"},
			want: Stickers{
				MigrateOnStart: true,
				Env:            "dev", LogLevel: "info", HTTPAddr: ":8080",
				MediaSlots:    1,
				IntakeGuard:   true,
				DatabaseURL:   "postgres://most:most@localhost:5432/most?sslmode=disable",
				TelegramToken: "t", TelegramMode: "polling", TelegramBotUsername: "most_stickers_bot",
				PublicURL: "http://localhost:8080", Support: "support@example.com", MosaicMessage: true,
			},
		},
		{name: "unknown intake guard", extra: map[string]string{"INTAKE_GUARD": "on"}, wantErr: "INTAKE_GUARD"},
		{name: "no support", extra: map[string]string{"STICKER_SUPPORT": ""}, wantErr: "STICKER_SUPPORT"},
		{name: "bad admin", extra: map[string]string{"STICKER_ADMIN_TG_ID": "me"}, wantErr: "STICKER_ADMIN_TG_ID"},
		{name: "bad flag", extra: map[string]string{"STICKER_MOSAIC_MESSAGE": "yes please"}, wantErr: "STICKER_MOSAIC_MESSAGE"},
		{name: "bad sales flag", extra: map[string]string{"STICKER_MOSAIC_SALES": "on sale"}, wantErr: "STICKER_MOSAIC_SALES"},
		{name: "bad support chat", extra: map[string]string{"FEEDBACK_CHAT_ID": "me"}, wantErr: "FEEDBACK_CHAT_ID"},
		{name: "webhook needs secret", extra: map[string]string{"TELEGRAM_MODE": "webhook"}, wantErr: "TELEGRAM_WEBHOOK_SECRET"},
		{
			name:  "prod with default polling needs no public url",
			extra: map[string]string{"APP_ENV": "prod"},
			want: Stickers{
				MigrateOnStart: true,
				Env:            "prod", LogLevel: "info", HTTPAddr: ":8080",
				MediaSlots:    1,
				DatabaseURL:   "postgres://most:most@localhost:5432/most?sslmode=disable",
				TelegramToken: "t", TelegramMode: "polling", TelegramBotUsername: "most_stickers_bot",
				Support: "support@example.com", MosaicMessage: true,
			},
		},
		{
			name:  "prod with explicit polling needs no public url",
			extra: map[string]string{"APP_ENV": "prod", "TELEGRAM_MODE": "polling"},
			want: Stickers{
				MigrateOnStart: true,
				Env:            "prod", LogLevel: "info", HTTPAddr: ":8080",
				MediaSlots:    1,
				DatabaseURL:   "postgres://most:most@localhost:5432/most?sslmode=disable",
				TelegramToken: "t", TelegramMode: "polling", TelegramBotUsername: "most_stickers_bot",
				Support: "support@example.com", MosaicMessage: true,
			},
		},
		{
			name:    "prod webhook needs public url",
			extra:   map[string]string{"APP_ENV": "prod", "TELEGRAM_MODE": "webhook", "TELEGRAM_WEBHOOK_SECRET": "sec"},
			wantErr: "PUBLIC_URL: required when TELEGRAM_MODE=webhook",
		},
		{
			name:  "prod webhook with public url",
			extra: map[string]string{"APP_ENV": "prod", "TELEGRAM_MODE": "webhook", "TELEGRAM_WEBHOOK_SECRET": "sec", "PUBLIC_URL": "https://stickers.example"},
			want: Stickers{
				MigrateOnStart: true,
				Env:            "prod", LogLevel: "info", HTTPAddr: ":8080",
				MediaSlots:    1,
				DatabaseURL:   "postgres://most:most@localhost:5432/most?sslmode=disable",
				TelegramToken: "t", TelegramMode: "webhook", TelegramBotUsername: "most_stickers_bot",
				TelegramWebhookSecret: "sec",
				PublicURL:             "https://stickers.example", Support: "support@example.com", MosaicMessage: true,
			},
		},
		{
			name:  "dev webhook keeps the default public url",
			extra: map[string]string{"TELEGRAM_MODE": "webhook", "TELEGRAM_WEBHOOK_SECRET": "sec"},
			want: Stickers{
				MigrateOnStart: true,
				Env:            "dev", LogLevel: "info", HTTPAddr: ":8080",
				MediaSlots:    1,
				DatabaseURL:   "postgres://most:most@localhost:5432/most?sslmode=disable",
				TelegramToken: "t", TelegramMode: "webhook", TelegramBotUsername: "most_stickers_bot",
				TelegramWebhookSecret: "sec",
				PublicURL:             "http://localhost:8080", Support: "support@example.com", MosaicMessage: true,
			},
		},
		{
			name:  "prod polling keeps an explicit public url",
			extra: map[string]string{"APP_ENV": "prod", "PUBLIC_URL": "https://stickers.example"},
			want: Stickers{
				MigrateOnStart: true,
				Env:            "prod", LogLevel: "info", HTTPAddr: ":8080",
				MediaSlots:    1,
				DatabaseURL:   "postgres://most:most@localhost:5432/most?sslmode=disable",
				TelegramToken: "t", TelegramMode: "polling", TelegramBotUsername: "most_stickers_bot",
				PublicURL: "https://stickers.example", Support: "support@example.com", MosaicMessage: true,
			},
		},
		{
			name:    "webhook secret is checked before public url",
			extra:   map[string]string{"APP_ENV": "prod", "TELEGRAM_MODE": "webhook"},
			wantErr: "TELEGRAM_WEBHOOK_SECRET",
		},
		{
			name:    "public url is checked before support",
			extra:   map[string]string{"APP_ENV": "prod", "TELEGRAM_MODE": "webhook", "TELEGRAM_WEBHOOK_SECRET": "sec", "STICKER_SUPPORT": ""},
			wantErr: "PUBLIC_URL",
		},
		{
			name:    "prod polling still needs support",
			extra:   map[string]string{"APP_ENV": "prod", "STICKER_SUPPORT": ""},
			wantErr: "STICKER_SUPPORT",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for _, k := range []string{"MIGRATE_ON_START", "MEDIA_SLOTS", "INTAKE_GUARD", "APP_ENV", "LOG_LEVEL", "PORT", "DATABASE_URL", "TELEGRAM_MODE", "TELEGRAM_WEBHOOK_SECRET", "PUBLIC_URL", "STICKER_ADMIN_TG_ID", "STICKER_MOSAIC_MESSAGE", "STICKER_MOSAIC_SALES", "FEEDBACK_CHAT_ID"} {
				t.Setenv(k, "")
			}
			for k, v := range valid {
				t.Setenv(k, v)
			}
			for k, v := range tc.extra {
				t.Setenv(k, v)
			}
			got, err := LoadStickers()
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}
