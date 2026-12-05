package main

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

func renderSchemaDoc(_ context.Context, root string) (string, error) {
	s, err := loadSchema(filepath.Join(root, "migrations"))
	if err != nil {
		return "", err
	}
	return renderSchema(s), nil
}

func renderSchema(s *schema) string {
	var b strings.Builder
	b.WriteString("# Схема базы данных\n\n")
	b.WriteString("Таблицы и колонки после всех миграций `migrations/` (секции `-- +goose Up`). " +
		"Полная справочная схема; правило 5–12 блоков относится к рукописным схемам.\n")
	b.WriteString("Таблицы очереди River создаются её собственными миграциями и здесь не показаны.\n\n")

	tables := s.sortedTables()
	b.WriteString("```mermaid\nerDiagram\n")
	for _, r := range relations(tables) {
		fmt.Fprintf(&b, "    %s\n", r)
	}
	for _, t := range tables {
		fmt.Fprintf(&b, "    %s {\n", t.Name)
		for _, c := range t.Columns {
			fmt.Fprintf(&b, "        %s %s%s\n", c.Type, c.Name, prefixed(" ", strings.Join(t.keys(c), ", ")))
		}
		b.WriteString("    }\n")
	}
	b.WriteString("```\n\n")

	b.WriteString("## Колонки\n\n| Таблица | Колонка | Тип | Null | Ключ |\n|---|---|---|---|---|\n")
	for _, t := range tables {
		for _, c := range t.Columns {
			null := "да"
			if c.NotNull || slices.Contains(t.PrimaryKey, c.Name) {
				null = "нет"
			}
			keys := t.keys(c)
			if i := slices.Index(keys, "FK"); i >= 0 {
				keys[i] = "FK → " + c.Ref
			}
			key := strings.Join(keys, ", ")
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n", t.Name, c.Name, c.Type, null, cell(key))
		}
	}

	b.WriteString("\n## Составные ключи\n\n")
	for _, t := range tables {
		if len(t.PrimaryKey) > 1 {
			fmt.Fprintf(&b, "- `%s`: PK (%s)\n", t.Name, strings.Join(t.PrimaryKey, ", "))
		}
		for _, u := range t.Uniques {
			if len(u) > 1 {
				fmt.Fprintf(&b, "- `%s`: UNIQUE (%s)\n", t.Name, strings.Join(u, ", "))
			}
		}
	}
	return b.String()
}

// keys lists the mermaid key markers of c: PK, FK, UK.
func (t *table) keys(c *column) []string {
	var keys []string
	if slices.Contains(t.PrimaryKey, c.Name) {
		keys = append(keys, "PK")
	}
	if c.Ref != "" {
		keys = append(keys, "FK")
	}
	for _, u := range t.Uniques {
		if slices.Contains(u, c.Name) {
			keys = append(keys, "UK")
			break
		}
	}
	return keys
}

// relations returns one erDiagram line per foreign key column, sorted.
func relations(tables []*table) []string {
	var lines []string
	for _, t := range tables {
		for _, c := range t.Columns {
			if c.Ref == "" {
				continue
			}
			parent, child := "||", "o{"
			if !c.NotNull && !slices.Contains(t.PrimaryKey, c.Name) {
				parent = "|o"
			}
			if t.uniqueAlone(c.Name) {
				child = "o|"
			}
			lines = append(lines, fmt.Sprintf("%s %s--%s %s : %s", c.Ref, parent, child, t.Name, mermaidLabel(c.Name)))
		}
	}
	sort.Strings(lines)
	return lines
}

// uniqueAlone reports whether the column on its own is the primary key or a
// unique key, which makes its foreign key one-to-one.
func (t *table) uniqueAlone(name string) bool {
	if slices.Equal(t.PrimaryKey, []string{name}) {
		return true
	}
	for _, u := range t.Uniques {
		if slices.Equal(u, []string{name}) {
			return true
		}
	}
	return false
}

func prefixed(prefix, s string) string {
	if s == "" {
		return ""
	}
	return prefix + s
}
