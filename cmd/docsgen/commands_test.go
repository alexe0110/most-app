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

func TestReadCommandsKeepsMenuOrder(t *testing.T) {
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
		{"files left out of the production build", map[string]string{
			"a.go":         menu(`{Command: "start", Description: text}`),
			"texts.go":     "package telegram\n\nconst text = \"How to start\"\n",
			"b_other.go":   "//go:build ignore\n\npackage telegram\n\nfunc Commands() []models.BotCommand { return nil }\n",
			"z_tagged.go":  "//go:build integration\n\npackage telegram\n\nconst text = \"Tagged\"\n",
			"z_windows.go": "package telegram\n\nconst text = \"Windows\"\n",
		}, []botCommand{start}},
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
		{"an empty directory", nil, "func Commands() not found"},
		{"no function", map[string]string{"a.go": textsFixture}, "func Commands() not found"},
		{"only a method", map[string]string{"a.go": "package telegram\n\nfunc (b Bot) Commands() []models.BotCommand { return nil }\n"}, "func Commands() not found"},
		{"only in a test file", map[string]string{"a_test.go": menuFixture}, "func Commands() not found"},
		{"only in a file left out of the build", map[string]string{"a.go": "//go:build ignore\n\n" + menuFixture}, "func Commands() not found"},
		{"a syntax error", map[string]string{"a.go": "package telegram\n\nfunc Commands( {\n"}, "a.go"},
		{"no body", map[string]string{"a.go": fn("")}, notLiteral},
		{"an empty body", map[string]string{"a.go": fn("{}")}, notLiteral},
		{"more than a return", map[string]string{"a.go": fn("{\n\tcmds := []models.BotCommand{{Command: \"a\", Description: \"b\"}}\n\treturn cmds\n}")}, notLiteral},
		{"a returned variable", map[string]string{"a.go": fn("{ return menu }")}, notLiteral},
		{"a returned call", map[string]string{"a.go": fn("{ return append(base(), extra...) }")}, notLiteral},
		{"a list of another type", map[string]string{"a.go": fn(`{ return []Command{{Command: "a", Description: "b"}} }`)}, notLiteral},
		{"a literal that is not a list", map[string]string{"a.go": fn(`{ return menu{{Command: "a", Description: "b"}} }`)}, notLiteral},
		{"a parenthesised list", map[string]string{"a.go": fn(`{ return ([]models.BotCommand{{Command: "a", Description: "b"}}) }`)}, notLiteral},
		{"an aliased models import", map[string]string{"a.go": fn(`{ return []tgmodels.BotCommand{{Command: "a", Description: "b"}} }`)}, notLiteral},
		{"an indexed entry", map[string]string{"a.go": menu(`0: {Command: "a", Description: "b"}`)}, "entry 1: not a {Command: ..., Description: ...} literal"},
		{"an empty list", map[string]string{"a.go": menu("")}, "returns no commands"},
		{"an entry that is not a literal", map[string]string{"a.go": menu(`{Command: "a", Description: "b"}, startCommand`)}, "entry 2: not a {Command: ..., Description: ...} literal"},
		{"unkeyed fields", map[string]string{"a.go": menu(`{"a", "b"}`)}, "entry 1: fields must be keyed"},
		{"a missing command", map[string]string{"a.go": menu(`{Description: "b"}`)}, "entry 1: both Command and Description must be set"},
		{"a missing description", map[string]string{"a.go": menu(`{Command: "a"}`)}, "entry 1: both Command and Description must be set"},
		{"an empty description", map[string]string{"a.go": menu(`{Command: "a", Description: ""}`)}, "entry 1: both Command and Description must be set"},
		{"an unknown field", map[string]string{"a.go": menu(`{Command: "a", Description: "b", Hidden: true}`)}, "entry 1: only the fields Command and Description are supported"},
		{"an unknown constant", map[string]string{"a.go": menu(`{Command: "a", Description: cmdDescA}`)}, "entry 1: cmdDescA is not a package-level constant"},
		{"a constant that is not a string", map[string]string{"a.go": menu(`{Command: "a", Description: maxTitle}`), "texts.go": textsFixture}, "entry 1: maxTitle is not a package-level constant"},
		{"a constant without a literal", map[string]string{"a.go": menu(`{Command: "a", Description: joined}`), "texts.go": "package telegram\n\nconst joined = \"a\" + \"b\"\n"}, "entry 1: joined is not a package-level constant"},
		{"a duplicated field", map[string]string{"a.go": menu(`{Command: "a", Command: "c", Description: "b"}`)}, "entry 1: field Command is set twice"},
		{"a repeated constant without a value", map[string]string{"a.go": menu(`{Command: "a", Description: second}`), "texts.go": "package telegram\n\nconst (\n\tfirst = \"b\"\n\tsecond\n)\n"}, "entry 1: second is not a package-level constant"},
		{"a parenthesised constant", map[string]string{"a.go": menu(`{Command: "a", Description: text}`), "texts.go": "package telegram\n\nconst text = (\"b\")\n"}, "entry 1: text is not a package-level constant"},
		{"a converted constant", map[string]string{"a.go": menu(`{Command: "a", Description: text}`), "texts.go": "package telegram\n\nconst text = label(\"b\")\n"}, "entry 1: text is not a package-level constant"},
		{"a parenthesised value", map[string]string{"a.go": menu(`{Command: "a", Description: ("b")}`)}, "entry 1: a value is neither a string literal nor a constant"},
		{"a concatenated value", map[string]string{"a.go": menu(`{Command: "a", Description: "b" + "c"}`)}, "entry 1: a value is neither a string literal nor a constant"},
		{"a newline in a description", map[string]string{"a.go": menu(`{Command: "a", Description: "b\nc"}`)}, "entry 1: field Description must be a single line"},
		{"a multiline raw description", map[string]string{"a.go": menu("{Command: \"a\", Description: `b\nc`}")}, "entry 1: field Description must be a single line"},
		{"a command Telegram rejects", map[string]string{"a.go": menu(`{Command: "a|b", Description: "b"}`)}, "entry 1: field Command may hold only a-z, 0-9 and _"},
		{"a variable", map[string]string{"a.go": menu(`{Command: "a", Description: text}`), "texts.go": "package telegram\n\nvar text = \"b\"\n"}, "entry 1: text is not a package-level constant"},
		{"a number", map[string]string{"a.go": menu(`{Command: "a", Description: 1}`)}, "entry 1: a value is neither a string literal nor a constant"},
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
}
