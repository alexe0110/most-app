package telegram

import (
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

// texts are the string constants of texts.go by name, concatenations folded.
func texts(t *testing.T) map[string]string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "texts.go", nil, parser.SkipObjectResolution)
	require.NoError(t, err)
	out := map[string]string{}
	ast.Inspect(f, func(n ast.Node) bool {
		spec, ok := n.(*ast.ValueSpec)
		if !ok {
			return true
		}
		var text strings.Builder
		ast.Inspect(spec.Values[0], func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok {
				part, err := strconv.Unquote(lit.Value)
				require.NoError(t, err)
				text.WriteString(part)
			}
			return true
		})
		out[spec.Names[0].Name] = text.String()
		return false
	})
	require.Greater(t, len(out), 10, "the texts are read")
	return out
}

// docs/texts.md, for every text at once.
func TestTexts(t *testing.T) {
	banned := []struct{ phrase, why string }{
		{"jpeg", "it is JPG"},
		{"успешно", "docs/texts.md rules it out"},
		{"скоро", "no promise of when a feature comes"},
		{"сохранил", "the bot keeps no files"},
		{"most stickers", "nothing leads there"},
	}
	// Most Files is named only on the way to it, which is there only when configured.
	toFiles := []string{"textToFiles", "btnToFiles", "btnOpenFiles"}
	fullStop := regexp.MustCompile(`[.!?]$`)
	heading := regexp.MustCompile(`^(%s )?<b>[^<]*[^<.:]</b>$`) // after an icon or on its own
	for name, text := range texts(t) {
		t.Run(name, func(t *testing.T) {
			for _, b := range banned {
				require.NotContains(t, strings.ToLower(text), b.phrase, b.why)
			}
			require.Equal(t, slices.Contains(toFiles, name), strings.Contains(strings.ToLower(text), "most files"))
			require.NotContains(t, text, "  ")
			require.NotRegexp(t, `[<>&]`, strings.NewReplacer("<b>", "", "</b>", "").Replace(text), "headings are all the markup there is")
			require.Equal(t, strings.Count(text, "<b>"), strings.Count(text, "</b>"))
			require.NotRegexp(t, `%[^s]`, text, "a number comes with its unit from units.go")
			require.NotRegexp(t, `\d`, text, "a number comes from its constant, through a non-breaking space")
			switch {
			case strings.HasPrefix(name, "text"):
				for line := range strings.SplitSeq(text, "\n") {
					// A line may also end with a colon before a list or with the support contact.
					if line != "" && !strings.HasSuffix(line, ":") && !strings.HasSuffix(line, "%s") && !heading.MatchString(line) {
						require.Regexp(t, fullStop, line, "a sentence has an end")
					}
				}
			case strings.HasPrefix(name, "toast"):
				require.NotRegexp(t, fullStop, text, "a toast has no full stop")
				require.LessOrEqual(t, utf8.RuneCountInString(text), 200, "the limit of answerCallbackQuery")
			case strings.HasPrefix(name, "cmdDesc"):
				require.NotRegexp(t, fullStop, text)
				require.LessOrEqual(t, utf8.RuneCountInString(text), 25, "one line of the menu, like a button")
			case strings.HasPrefix(name, "caption"), strings.HasPrefix(name, "btn"), strings.HasPrefix(name, "part"):
				require.NotRegexp(t, fullStop, text, "a caption, a button and a part of a phrase have no full stop")
			case strings.HasPrefix(name, "unit"), strings.HasPrefix(name, "name"):
			default:
				t.Errorf("%s: name it by its kind, so that its rules are checked", name)
			}
		})
	}
}

// Every command of the menu but /start and /help is explained in /help, and no
// text sends the user to a command the bot does not have.
func TestTexts_commands(t *testing.T) {
	menu := map[string]bool{}
	for _, c := range Commands() {
		menu["/"+c.Command] = true
		if c.Command != "start" && c.Command != "help" {
			require.Contains(t, textHelp, "/"+c.Command)
			require.Contains(t, textHelpOn, "/"+c.Command)
		}
	}
	for name, text := range texts(t) {
		for _, cmd := range regexp.MustCompile(`/[a-z]+`).FindAllString(strings.ReplaceAll(text, "</b>", ""), -1) {
			require.True(t, menu[cmd], "%s names %s", name, cmd)
		}
	}
}
