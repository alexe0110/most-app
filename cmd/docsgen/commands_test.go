package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

const menuFixture = `package telegram

func Commands() []models.BotCommand {
	return []models.BotCommand{
		{Command: "start", Description: cmdDescStart},
		{Command: "list", Description: "Documents"},
		{Description: cmdDescHelp, Command: cmdHelp},
	}
}
`

const textsFixture = `package telegram

const cmdHelp = "help"

const (
	maxTitle     = 10
	cmdDescStart = "How to start"
	cmdDescHelp  string = "What | can do"
)
`

// writePackage writes the files of one package to a temporary directory.
func writePackage(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, src := range files {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(src), 0o600))
	}
	return dir
}

// menu is a package whose func Commands() returns the given list entries.
func menu(entries string) string {
	return "package telegram\n\nfunc Commands() []models.BotCommand {\n\treturn []models.BotCommand{" + entries + "}\n}\n"
}

func TestReadCommands(t *testing.T) {
	start := botCommand{Command: "start", Description: "How to start"}
	list := botCommand{Command: "list", Description: "Documents"}
	help := botCommand{Command: "help", Description: "What | can do"}

	tests := []struct {
		name  string
		files map[string]string
		want  []botCommand
	}{
		{"literals", map[string]string{"telegram.go": menu(`{Command: "start", Description: "How to start"}, {Command: "list", Description: "Documents"}`)}, []botCommand{start, list}},
		{"the reverse order", map[string]string{"telegram.go": menu(`{Command: "list", Description: "Documents"}, {Command: "start", Description: "How to start"}`)}, []botCommand{list, start}},
		{"a raw string", map[string]string{"telegram.go": menu("{Command: `start`, Description: `How to start`}")}, []botCommand{start}},
		{"a constant block with several names per line", map[string]string{
			"a.go":     menu(`{Command: cmdStart, Description: descStart}, {Command: cmdList, Description: descList}`),
			"texts.go": "package telegram\n\nconst (\n\tcmdStart, descStart = \"start\", \"How to start\"\n\tcmdList, descList = `list`, `Documents`\n)\n",
		}, []botCommand{start, list}},
		{"constants of another file", map[string]string{"telegram.go": menuFixture, "texts.go": textsFixture}, []botCommand{start, list, help}},
		{"a method of the same name is not the menu", map[string]string{
			"a.go":        "package telegram\n\nfunc (b Bot) Commands() []models.BotCommand { return nil }\n",
			"telegram.go": menuFixture, "texts.go": textsFixture,
		}, []botCommand{start, list, help}},
		{"a method on a pointer is not the menu", map[string]string{
			"a.go":        "package telegram\n\nfunc (b *Bot) Commands() []models.BotCommand { return nil }\n",
			"telegram.go": menuFixture, "texts.go": textsFixture,
		}, []botCommand{start, list, help}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readCommands(writePackage(t, tt.files))
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestReadCommandsFails(t *testing.T) {
	const notLiteral = "must be a single return of a []models.BotCommand literal"
	fn := func(body string) string {
		return "package telegram\n\nfunc Commands() []models.BotCommand " + body + "\n"
	}
	tests := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"no function", map[string]string{"a.go": textsFixture}, "func Commands() not found"},
		{"only in a test file", map[string]string{"a_test.go": menuFixture}, "func Commands() not found"},
		{"a syntax error", map[string]string{"a.go": "package telegram\n\nfunc Commands( {\n"}, "a.go"},
		{"no body", map[string]string{"a.go": fn("")}, notLiteral},
		{"a body that is not a return", map[string]string{"a.go": fn(`{ panic("no menu") }`)}, notLiteral},
		{"more than a return", map[string]string{"a.go": fn("{\n\tcmds := []models.BotCommand{{Command: \"a\", Description: \"b\"}}\n\treturn cmds\n}")}, notLiteral},
		{"a returned call", map[string]string{"a.go": fn("{ return append(base(), extra...) }")}, notLiteral},
		{"a list of another type", map[string]string{"a.go": fn(`{ return []Command{{Command: "a", Description: "b"}} }`)}, notLiteral},
		{"a literal that is not a list", map[string]string{"a.go": fn(`{ return menu{{Command: "a", Description: "b"}} }`)}, notLiteral},
		{"an indexed entry", map[string]string{"a.go": menu(`0: {Command: "a", Description: "b"}`)}, "entry 1: not a {Command: ..., Description: ...} literal"},
		{"an empty list", map[string]string{"a.go": menu("")}, "returns no commands"},
		{"an entry that is not a literal", map[string]string{"a.go": menu(`{Command: "a", Description: "b"}, startCommand`)}, "entry 2: not a {Command: ..., Description: ...} literal"},
		{"unkeyed fields", map[string]string{"a.go": menu(`{"a", "b"}`)}, "entry 1: fields must be keyed"},
		{"a missing command", map[string]string{"a.go": menu(`{Description: "b"}`)}, "entry 1: both Command and Description must be set"},
		{"a missing description", map[string]string{"a.go": menu(`{Command: "a"}`)}, "entry 1: both Command and Description must be set"},
		{"an unknown field", map[string]string{"a.go": menu(`{Command: "a", Description: "b", Hidden: true}`)}, "entry 1: only the fields Command and Description are supported"},
		{"a constant that is not a string", map[string]string{"a.go": menu(`{Command: "a", Description: maxTitle}`), "texts.go": textsFixture}, "entry 1: maxTitle is not a package-level constant"},
		{"a concatenated value", map[string]string{"a.go": menu(`{Command: "a", Description: "b" + "c"}`)}, "entry 1: a value is neither a string literal nor a constant"},
		{"a newline in a description", map[string]string{"a.go": menu(`{Command: "a", Description: "b\nc"}`)}, "entry 1: field Description must be a single line"},
		{"a variable", map[string]string{"a.go": menu(`{Command: "a", Description: text}`), "texts.go": "package telegram\n\nvar text = \"b\"\n"}, "entry 1: text is not a package-level constant"},
		{"a call", map[string]string{"a.go": menu(`{Command: "a", Description: describe("a")}`)}, "entry 1: a value is neither a string literal nor a constant"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := writePackage(t, tt.files)
			_, err := readCommands(dir)
			require.ErrorContains(t, err, tt.want)
			require.ErrorContains(t, err, dir)
		})
	}
}

func TestRenderCommandsEscapesCells(t *testing.T) {
	out := renderCommands([]botCommand{{Command: "help", Description: "What | can do"}})
	require.Contains(t, out, "| `/help` | What \\| can do |")
}

func TestRenderCommandsDocCoversEveryBot(t *testing.T) {
	out, err := renderCommandsDoc("../..")
	require.NoError(t, err)
	require.Contains(t, out, "## Most Files")
	require.Contains(t, out, "(../products/most-files.md)")
	require.Contains(t, out, "| `/convert` |")
	require.Contains(t, out, "## Most Stickers")
	require.Contains(t, out, "(../products/most-stickers.md)")
	require.Contains(t, out, "| `/paysupport` |")
	require.Contains(t, out, "## Most Tools")
	require.Contains(t, out, "(../products/most-tools.md)")
	require.Contains(t, out, "| `/privacy` |")
}
