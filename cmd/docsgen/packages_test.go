package main

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBuildGraphKeepsAppPackagesAndTheirImports(t *testing.T) {
	mod := &struct{ Path string }{Path: "example.com/app"}
	pkgs := []goPackage{
		{ImportPath: "example.com/app/internal/platform/tg", Doc: "Package tg talks to Telegram.", Module: mod},
		{ImportPath: "example.com/app/cmd/bot", Module: mod, Imports: []string{
			"fmt", "example.com/app/internal/platform/tg", "example.com/app/internal/bot",
		}},
		{ImportPath: "example.com/app/internal/bot", Module: mod},
		{ImportPath: "example.com/app/internal/docsbot/docsbottest", Module: mod, Imports: []string{"example.com/app/internal/bot"}},
		{ImportPath: "example.com/app/cmd/docsgen", Module: mod, Imports: []string{"example.com/app/internal/bot"}},
		{ImportPath: "example.com/app/tests/e2e", Module: mod},
		{ImportPath: "fmt"},
	}

	g := buildGraph(pkgs)

	var paths []string
	for _, n := range g.Nodes {
		paths = append(paths, n.Path)
	}
	require.Equal(t, []string{"cmd/bot", "internal/bot", "internal/platform/tg"}, paths)
	require.Equal(t, [][2]string{{"cmd/bot", "internal/bot"}, {"cmd/bot", "internal/platform/tg"}}, g.Edges)
	require.Equal(t, "Package tg talks to Telegram.", g.Nodes[2].Doc)
}

func TestMermaidOutputIsWellFormed(t *testing.T) {
	g := pkgGraph{
		Nodes: []pkgNode{
			{Path: "cmd/docs-bot"},
			{Path: "internal/docsbot"},
			{Path: "internal/docsbot/telegram/converter"},
			{Path: "internal/platform/tg"},
			{Path: "migrations"},
		},
		Edges: [][2]string{{"cmd/docs-bot", "internal/docsbot"}, {"internal/platform/tg", "migrations"}},
	}
	out := renderPackages(g)

	tests := []struct {
		name string
		re   *regexp.Regexp
	}{
		{name: "node", re: regexp.MustCompile(`^\s+(\S+)\[(.*)\]$`)},
		{name: "edge", re: regexp.MustCompile(`^\s+(\S+) --> (\S+)$`)},
	}
	idOK := regexp.MustCompile(`^[A-Za-z0-9_]+$`)
	labelOK := regexp.MustCompile(`^"[^"]+"$`)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			matched := 0
			for _, line := range strings.Split(out, "\n") {
				m := tt.re.FindStringSubmatch(strings.TrimPrefix(line, "    subgraph"))
				if m == nil {
					continue
				}
				matched++
				require.Regexp(t, idOK, m[1], line)
				if tt.name == "node" {
					require.Regexp(t, labelOK, m[2], line)
				} else {
					require.Regexp(t, idOK, m[2], line)
				}
			}
			require.NotZero(t, matched)
		})
	}
	require.Contains(t, out, `p_cmd_docs_bot["cmd/docs-bot"]`)
}

func TestMermaidID(t *testing.T) {
	tests := []struct{ in, want string }{
		{in: "docsbot/telegram", want: "docsbot_telegram"},
		{in: "cmd/docs-bot", want: "cmd_docs_bot"},
		{in: "ok_1", want: "ok_1"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			require.Equal(t, tt.want, mermaidID(tt.in))
		})
	}
}

func TestMermaidLabelQuotes(t *testing.T) {
	require.Equal(t, `"a/b"`, mermaidLabel("a/b"))
	require.Equal(t, `"say #quot;hi#quot;"`, mermaidLabel(`say "hi"`))
}
