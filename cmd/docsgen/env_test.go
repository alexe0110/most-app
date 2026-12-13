package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const configFixture = `package config

import (
	"fmt"
	"os"
)

type Config struct {
	Env      string // dev | prod
	Token    string // bot token
	Mode     string // polling | webhook
	Secret   string // webhook secret
	// URL is the public base.
	URL      string
	ChatID   int64 // feedback chat
	ClientID string
	ClientSecret string
	Folder   string // root folder
}

func Load() (Config, error) {
	env := getenv("APP_ENV", "dev-default-value")
	url := os.Getenv("PUBLIC_URL")
	chatID, err := parseChatID(os.Getenv("CHAT_ID"))
	if err != nil {
		return Config{}, err
	}
	cfg := Config{
		Env:          env,
		Token:        os.Getenv("TOKEN"),
		Mode:         getenv("MODE", "polling-default-value"),
		Secret:       os.Getenv("SECRET"),
		URL:          url,
		ChatID:       chatID,
		ClientID:     os.Getenv("CLIENT_ID"),
		ClientSecret: os.Getenv("CLIENT_SECRET"),
		Folder:       getenv("FOLDER", rootFolderDefault),
	}
	return cfg, cfg.validate()
}

func (c Config) validate() error {
	if c.Env != "dev" {
		return fmt.Errorf("APP_ENV: unknown value %q", c.Env)
	}
	if c.Token == "" {
		return fmt.Errorf("TOKEN: must not be empty")
	}
	if c.Mode == "webhook" && c.Secret == "" {
		return fmt.Errorf("SECRET: required when MODE=webhook")
	}
	if c.URL == "" {
		return fmt.Errorf("PUBLIC_URL: required in prod")
	}
	if (c.ClientID == "") != (c.ClientSecret == "") {
		return fmt.Errorf("CLIENT_ID, CLIENT_SECRET: set both or neither")
	}
	return nil
}
`

func TestParseEnvReadsKeysRequirementsAndComments(t *testing.T) {
	vars, err := parseEnv(configFixture)
	require.NoError(t, err)

	got := map[string]envVar{}
	var keys []string
	for _, v := range vars {
		got[v.Key] = v
		keys = append(keys, v.Key)
	}
	require.Equal(t, []string{"APP_ENV", "CHAT_ID", "CLIENT_ID", "CLIENT_SECRET", "FOLDER", "MODE", "PUBLIC_URL", "SECRET", "TOKEN"}, keys)

	tests := []struct {
		key  string
		want envVar
	}{
		{key: "APP_ENV", want: envVar{Key: "APP_ENV", Required: "нет", HasDefault: true, Description: "dev | prod"}},
		{key: "TOKEN", want: envVar{Key: "TOKEN", Required: "да", Description: "bot token"}},
		{key: "SECRET", want: envVar{Key: "SECRET", Required: "при MODE=webhook", Description: "webhook secret"}},
		{key: "PUBLIC_URL", want: envVar{Key: "PUBLIC_URL", Required: "в prod", Description: "URL is the public base."}},
		{key: "CHAT_ID", want: envVar{Key: "CHAT_ID", Required: "нет", Description: "feedback chat"}},
		{key: "CLIENT_ID", want: envVar{Key: "CLIENT_ID", Required: "парой (оба или ни одного)"}},
		{key: "CLIENT_SECRET", want: envVar{Key: "CLIENT_SECRET", Required: "парой (оба или ни одного)"}},
		{key: "FOLDER", want: envVar{Key: "FOLDER", Required: "нет", HasDefault: true, Description: "root folder"}},
	}
	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			require.Equal(t, tt.want, got[tt.key])
		})
	}
}

func TestRenderEnvHidesDefaultValues(t *testing.T) {
	vars, err := parseEnv(configFixture)
	require.NoError(t, err)
	out := renderEnv(vars)

	for _, secret := range []string{"dev-default-value", "polling-default-value", "rootFolderDefault"} {
		require.NotContains(t, out, secret)
	}
	require.Contains(t, out, "| `APP_ENV` | нет | есть | dev \\| prod |")
}

func TestParseEnvFails(t *testing.T) {
	tests := []struct {
		name string
		src  string
	}{
		{"without Load", "package config\n\nfunc validate() error { return nil }\n"},
		{"a line comment names a default", strings.Replace(configFixture, "// root folder", "// root folder, default rootFolderDefault", 1)},
		{"a doc comment names a default", strings.Replace(configFixture, "// URL is the public base.", "// URL is the public base. Defaults to localhost in dev.", 1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseEnv(tt.src)
			require.Error(t, err)
		})
	}
}

func TestRenderEnvDocCoversEveryBot(t *testing.T) {
	out, err := renderEnvDoc(t.Context(), "../..")
	require.NoError(t, err)
	require.Contains(t, out, "## Most Files")
	require.Contains(t, out, "| `GOOGLE_CLIENT_ID` | да |")
	require.Contains(t, out, "## Most Stickers")
	require.Contains(t, out, "| `STICKER_SUPPORT` | да |")
	require.Contains(t, out, "| `TELEGRAM_TOKEN` | да |", "requirements of the shared validate are read")
}
