package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// header opens every generated file so nobody edits it by hand.
const header = "<!-- Сгенерировано make docs (cmd/docsgen) — не править руками. -->\n\n"

func main() {
	root := flag.String("root", ".", "repository root")
	out := flag.String("out", "docs/generated", "output directory, relative to -root unless absolute")
	flag.Parse()

	if err := run(context.Background(), *root, *out); err != nil {
		fmt.Fprintln(os.Stderr, "docsgen:", err)
		os.Exit(1)
	}
}

// generator renders one output file from the repository at root.
type generator struct {
	file   string
	render func(ctx context.Context, root string) (string, error)
}

func run(ctx context.Context, root, out string) error {
	if !filepath.IsAbs(out) {
		out = filepath.Join(root, out)
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", out, err)
	}

	generators := []generator{
		{file: "schema.md", render: renderSchemaDoc},
		{file: "env.md", render: renderEnvDoc},
		{file: "commands.md", render: renderCommandsDoc},
		{file: "packages.md", render: renderPackagesDoc},
	}
	for _, g := range generators {
		body, err := g.render(ctx, root)
		if err != nil {
			return fmt.Errorf("%s: %w", g.file, err)
		}
		path := filepath.Join(out, g.file)
		if err := os.WriteFile(path, []byte(header+strings.TrimRight(body, "\n")+"\n"), 0o644); err != nil {
			return fmt.Errorf("write %s: %w", path, err)
		}
	}
	return nil
}

// cell makes text safe for a markdown table cell.
func cell(s string) string {
	if s == "" {
		return "—"
	}
	return strings.ReplaceAll(s, "|", `\|`)
}
