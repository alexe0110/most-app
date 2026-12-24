package main

import (
	"go/ast"
	"go/parser"
	"go/token"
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

// parseEnv reads the Config of one source file; validators are the receivers
// whose validate methods the spec lists.
func parseEnv(src string, validators ...string) ([]envVar, error) {
	f, err := parser.ParseFile(token.NewFileSet(), "config.go", src, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	return parseEnvSpec([]*ast.File{f}, envSpec{Load: "Load", Type: "Config", Validators: validators})
}

func TestParseEnvReadsKeysRequirementsAndComments(t *testing.T) {
	vars, err := parseEnv(configFixture, "Config")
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
	vars, err := parseEnv(configFixture, "Config")
	require.NoError(t, err)
	out := renderEnv(vars)

	for _, secret := range []string{"dev-default-value", "polling-default-value", "rootFolderDefault"} {
		require.NotContains(t, out, secret)
	}
	require.Contains(t, out, "| `APP_ENV` | нет | есть | dev \\| prod |")
}

func TestParseEnvFails(t *testing.T) {
	config := []string{"Config"}
	tests := []struct {
		name       string
		src        string
		validators []string
		want       string
	}{
		{"without Load", "package config\n\nfunc (c Config) validate() error { return nil }\n", config, "func Load not found"},
		{"one of the validators is missing", configFixture, []string{"Config", "Migration"}, "Migration.validate not found"},
		{"no validators are listed", configFixture, nil, "no validators listed for Config"},
		{"Load reads no variables", "package config\n\nfunc Load() (Config, error) { return Config{}, nil }\n\nfunc (c Config) validate() error { return nil }\n", config, "no variables found"},
		{"a line comment names a default", strings.Replace(configFixture, "// root folder", "// root folder, default rootFolderDefault", 1), config, "the comment of FOLDER mentions a default"},
		{"a doc comment names a default", strings.Replace(configFixture, "// URL is the public base.", "// URL is the public base. Defaults to localhost in dev.", 1), config, "the comment of PUBLIC_URL mentions a default"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseEnv(tt.src, tt.validators...)
			require.ErrorContains(t, err, tt.want)
		})
	}
}

func TestRenderEnvDocCoversEveryBot(t *testing.T) {
	out, err := renderEnvDoc("../..")
	require.NoError(t, err)
	require.Contains(t, out, "## Most Files")
	require.Contains(t, out, "| `GOOGLE_CLIENT_ID` | да |")
	require.Contains(t, out, "## Most Stickers")
	require.Contains(t, out, "| `STICKER_SUPPORT` | да |")
	require.Contains(t, out, "| `TELEGRAM_TOKEN` | да |", "requirements of the shared validate are read")
	_, tools, found := strings.Cut(out, "## Most Tools")
	require.True(t, found)
	for _, row := range []string{
		"| `APP_ENV` | да | — |", "| `TELEGRAM_TOKEN` | да |", "| `TELEGRAM_BOT_USERNAME` | да |", "| `TOOLS_SUPPORT` | да |",
		"| `PUBLIC_URL` | при TELEGRAM_MODE=webhook |", "| `TELEGRAM_WEBHOOK_SECRET` | при TELEGRAM_MODE=webhook |",
	} {
		require.Contains(t, tools, row)
	}
	require.NotContains(t, tools, "DATABASE_URL", "the bot has no database")
}
