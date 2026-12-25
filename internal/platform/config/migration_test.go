package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMigrationMode(t *testing.T) {
	tests := []struct {
		name, configured string
		args             []string
		migrate, invalid bool
	}{
		{name: "runtime"},
		{name: "migration", configured: "docsbot", args: []string{"migrate"}, migrate: true},
		{name: "local migration", args: []string{"migrate"}, migrate: true},
		{name: "unknown command", args: []string{"other"}, invalid: true},
		{name: "wrong bot argument", args: []string{"migrate", "stickerbot"}, invalid: true},
		{name: "wrong service", configured: "stickerbot", args: []string{"migrate"}, invalid: true},
		{name: "wrong service at runtime", configured: "stickerbot", invalid: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("BOT", tt.configured)
			mode, err := MigrationMode(tt.args, "docsbot")
			if tt.invalid {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.migrate, mode)
		})
	}
}

func TestRuntimeMode(t *testing.T) {
	tests := []struct {
		name, configured string
		args             []string
		wantErr          string
	}{
		{name: "local run"},
		{name: "own service", configured: "toolsbot"},
		{name: "wrong service", configured: "docsbot", wantErr: "BOT does not match toolsbot binary"},
		{name: "migrate", args: []string{"migrate"}, wantErr: "usage: toolsbot"},
		{name: "unknown command", args: []string{"other"}, wantErr: "usage: toolsbot"},
		{name: "wrong service comes first", configured: "docsbot", args: []string{"migrate"}, wantErr: "BOT does not match"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("BOT", tt.configured)
			err := RuntimeMode(tt.args, "toolsbot")
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestLoadMigration_databaseOnly(t *testing.T) {
	for _, key := range []string{"TELEGRAM_TOKEN", "GOOGLE_CLIENT_ID", "GOOGLE_CLIENT_SECRET", "TOKEN_ENC_KEY", "PUBLIC_URL", "STICKER_SUPPORT"} {
		t.Setenv(key, "")
	}
	t.Setenv("APP_ENV", "prod")
	t.Setenv("DATABASE_URL", "postgres://local/db")
	t.Setenv("LOG_LEVEL", "info")
	t.Setenv("MIGRATE_ON_START", "false")
	cfg, err := LoadMigration()
	require.NoError(t, err)
	require.Equal(t, Migration{DatabaseURL: "postgres://local/db", LogLevel: "info"}, cfg)
}
