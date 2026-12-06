package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// goListTimeout bounds "go list"; it only reads sources, so a minute is plenty.
const goListTimeout = time.Minute

// goPackage holds the fields of "go list -json" the package map needs.
type goPackage struct {
	ImportPath string
	Doc        string
	Imports    []string
	Module     *struct{ Path string }
}

// pkgNode is one package of the map, path relative to the module root.
type pkgNode struct {
	Path string
	Doc  string
}

type pkgGraph struct {
	Nodes []pkgNode   // sorted by path
	Edges [][2]string // importer, imported; sorted
}

// skipped reports test support packages and the generator itself: not part of the app.
func skipped(rel string) bool {
	switch rel {
	case "cmd/docsgen", "internal/docsbot/docsbottest", "internal/platform/db/dbtest", "tests/e2e":
		return true
	}
	return false
}

func renderPackagesDoc(ctx context.Context, root string) (string, error) {
	pkgs, err := goList(ctx, root)
	if err != nil {
		return "", err
	}
	return renderPackages(buildGraph(pkgs)), nil
}

func goList(ctx context.Context, root string) ([]goPackage, error) {
	ctx, cancel := context.WithTimeout(ctx, goListTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "list", "-json", "./...")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return nil, fmt.Errorf("go list: %w: %s", err, bytes.TrimSpace(exit.Stderr))
		}
		return nil, fmt.Errorf("go list: %w", err)
	}
	var pkgs []goPackage
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p goPackage
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			return pkgs, nil
		} else if err != nil {
			return nil, fmt.Errorf("decode go list: %w", err)
		}
		pkgs = append(pkgs, p)
	}
}

// buildGraph keeps the module's own packages and the imports between them.
func buildGraph(pkgs []goPackage) pkgGraph {
	rel := map[string]string{} // import path -> path relative to the module
	for _, p := range pkgs {
		if p.Module == nil {
			continue
		}
		r := strings.TrimPrefix(strings.TrimPrefix(p.ImportPath, p.Module.Path), "/")
		if !skipped(r) {
			rel[p.ImportPath] = r
		}
	}
	var g pkgGraph
	for _, p := range pkgs {
		from, ok := rel[p.ImportPath]
		if !ok {
			continue
		}
		g.Nodes = append(g.Nodes, pkgNode{Path: from, Doc: p.Doc})
		for _, imp := range p.Imports {
			if to, ok := rel[imp]; ok {
				g.Edges = append(g.Edges, [2]string{from, to})
			}
		}
	}
	slices.SortFunc(g.Nodes, func(a, b pkgNode) int { return strings.Compare(a.Path, b.Path) })
	slices.SortFunc(g.Edges, func(a, b [2]string) int {
		return strings.Compare(a[0]+" "+a[1], b[0]+" "+b[1])
	})
	return g
}

// shortName drops "internal/": "internal/docsbot/telegram" -> "docsbot/telegram".
func shortName(path string) string { return strings.TrimPrefix(path, "internal/") }

func nodeID(path string) string { return "p_" + mermaidID(shortName(path)) }

func renderPackages(g pkgGraph) string {
	var b strings.Builder
	b.WriteString("# Пакеты\n\n")
	b.WriteString("Пакеты модуля и импорты между ними, по `go list` (без тестовых пакетов). " +
		"Полная справочная схема; правило 5–12 блоков относится к рукописным схемам.\n\n")
	b.WriteString("```mermaid\nflowchart LR\n")
	// Subgraphs of the map, matched by path prefix.
	groups := []struct{ id, title, prefix string }{
		{"sg_cmd", "cmd", "cmd/"},
		{"sg_docsbot", "internal/docsbot", "internal/docsbot"},
		{"sg_platform", "internal/platform", "internal/platform/"},
		{"sg_migrations", "migrations", "migrations"},
	}
	placed := map[string]bool{}
	for _, grp := range groups {
		fmt.Fprintf(&b, "    subgraph %s[%s]\n", grp.id, mermaidLabel(grp.title))
		for _, n := range g.Nodes {
			if !placed[n.Path] && strings.HasPrefix(n.Path, grp.prefix) {
				placed[n.Path] = true
				fmt.Fprintf(&b, "        %s[%s]\n", nodeID(n.Path), mermaidLabel(shortName(n.Path)))
			}
		}
		b.WriteString("    end\n")
	}
	for _, n := range g.Nodes {
		if !placed[n.Path] {
			fmt.Fprintf(&b, "    %s[%s]\n", nodeID(n.Path), mermaidLabel(shortName(n.Path)))
		}
	}
	for _, e := range g.Edges {
		fmt.Fprintf(&b, "    %s --> %s\n", nodeID(e[0]), nodeID(e[1]))
	}
	b.WriteString("```\n\n| Пакет | Назначение |\n|---|---|\n")
	for _, n := range g.Nodes {
		fmt.Fprintf(&b, "| `%s` | %s |\n", n.Path, cell(n.Doc))
	}
	return b.String()
}
