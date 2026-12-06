package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// The parser understands only the DDL forms the migrations use. Anything else
// that changes columns or keys must fail loudly, so a new migration form is
// noticed instead of silently giving a wrong schema.

type column struct {
	Name    string
	Type    string
	NotNull bool
	Ref     string // referenced table; empty when the column is not a foreign key
}

type table struct {
	Name       string
	Columns    []*column
	PrimaryKey []string
	Uniques    [][]string
}

type schema struct {
	tables map[string]*table
}

func newSchema() *schema { return &schema{tables: map[string]*table{}} }

// sortedTables returns the tables by name so the output is stable.
func (s *schema) sortedTables() []*table {
	out := make([]*table, 0, len(s.tables))
	for _, t := range s.tables {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// loadSchema applies the Up sections of all migrations in dir, in file name order.
func loadSchema(dir string) (*schema, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.sql"))
	if err != nil {
		return nil, fmt.Errorf("list migrations: %w", err)
	}
	sort.Strings(files)
	s := newSchema()
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			return nil, fmt.Errorf("read migration: %w", err)
		}
		if err := s.apply(filepath.Base(f), string(src)); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// stripBlockComments drops /* ... */ comments, which may hide a semicolon.
func stripBlockComments(s string) string {
	for {
		start := strings.Index(s, "/*")
		if start < 0 {
			return s
		}
		end := strings.Index(s[start+2:], "*/")
		if end < 0 {
			return s[:start]
		}
		s = s[:start] + " " + s[start+2+end+2:]
	}
}

// apply runs the Up section of one migration against the schema.
func (s *schema) apply(file, src string) error {
	for _, stmt := range splitTopLevel(stripBlockComments(upSection(src)), ';') {
		stmt = strings.ToLower(strings.Join(strings.Fields(stmt), " "))
		var err error
		switch {
		case strings.HasPrefix(stmt, "create table "):
			err = s.createTable(strings.TrimPrefix(stmt, "create table "))
		case strings.HasPrefix(stmt, "alter table "):
			err = s.alterTable(strings.TrimPrefix(stmt, "alter table "))
		}
		if err != nil {
			return fmt.Errorf("%s: %w in %q", file, err, stmt)
		}
	}
	return nil
}

// upSection returns the Up part of a goose migration without comments and
// without StatementBegin..StatementEnd blocks (function bodies).
func upSection(src string) string {
	var b strings.Builder
	inUp, inBlock := false, false
	for _, line := range strings.Split(src, "\n") {
		switch strings.TrimSpace(line) {
		case "-- +goose Up":
			inUp = true
			continue
		case "-- +goose Down":
			return b.String()
		case "-- +goose StatementBegin":
			inBlock = true
			continue
		case "-- +goose StatementEnd":
			inBlock = false
			continue
		}
		if !inUp || inBlock {
			continue
		}
		if i := strings.Index(line, "--"); i >= 0 {
			line = line[:i]
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return b.String()
}

// splitTopLevel splits s on sep outside parentheses and single-quoted strings.
func splitTopLevel(s string, sep rune) []string {
	var parts []string
	depth, quoted, start := 0, false, 0
	for i, r := range s {
		switch {
		case r == '\'':
			quoted = !quoted
		case quoted:
		case r == '(':
			depth++
		case r == ')':
			depth--
		case r == sep && depth == 0:
			parts = appendNonEmpty(parts, s[start:i])
			start = i + 1
		}
	}
	return appendNonEmpty(parts, s[start:])
}

func appendNonEmpty(parts []string, p string) []string {
	if p = strings.TrimSpace(p); p != "" {
		parts = append(parts, p)
	}
	return parts
}

func (s *schema) createTable(rest string) error {
	rest = strings.TrimPrefix(rest, "if not exists ")
	open, end := strings.Index(rest, "("), strings.LastIndex(rest, ")")
	if open < 0 || end < open {
		return fmt.Errorf("create table without a column list")
	}
	t := &table{Name: strings.TrimSpace(rest[:open])}
	for _, item := range splitTopLevel(rest[open+1:end], ',') {
		if err := t.addItem(item); err != nil {
			return err
		}
	}
	s.tables[t.Name] = t
	return nil
}

// addItem handles one element of a create table list: a column or a table constraint.
func (t *table) addItem(item string) error {
	if strings.HasPrefix(item, "constraint ") {
		fields := strings.SplitN(item, " ", 3)
		if len(fields) < 3 {
			return fmt.Errorf("constraint without a body")
		}
		item = fields[2]
	}
	switch {
	case startsWord(item, "primary key"):
		t.PrimaryKey = parenList(item)
	case startsWord(item, "unique") && strings.Contains(item, "("):
		t.Uniques = append(t.Uniques, parenList(item))
	case startsWord(item, "check"), startsWord(item, "foreign key"), startsWord(item, "exclude"):
		// Checks don't change the column set; foreign keys are taken from column references.
	default:
		return t.addColumn(item)
	}
	return nil
}

// startsWord reports whether s begins with the keyword kw as a whole word, so a
// column named check_at or exclude_reason is not taken for a constraint.
func startsWord(s, kw string) bool {
	rest, ok := strings.CutPrefix(s, kw)
	return ok && (rest == "" || rest[0] == ' ' || rest[0] == '(')
}

// addColumn parses "name type [not null] [primary key] [unique] [references t (c)] ...".
func (t *table) addColumn(def string) error {
	fields := strings.Fields(stripParens(def))
	if len(fields) < 2 {
		return fmt.Errorf("column without a type: %q", def)
	}
	c := &column{Name: fields[0], Type: fields[1]}
	for i := 2; i < len(fields); i++ {
		next := ""
		if i+1 < len(fields) {
			next = fields[i+1]
		}
		switch {
		case fields[i] == "not" && next == "null":
			c.NotNull = true
		case fields[i] == "primary" && next == "key":
			t.PrimaryKey = []string{c.Name}
		case fields[i] == "unique":
			t.Uniques = append(t.Uniques, []string{c.Name})
		case fields[i] == "references" && next != "":
			c.Ref = next
		}
	}
	t.Columns = append(t.Columns, c)
	return nil
}

// stripParens drops everything inside parentheses, so check expressions and
// default calls can't be mistaken for column flags.
func stripParens(s string) string {
	var b strings.Builder
	depth := 0
	for _, r := range s {
		switch {
		case r == '(':
			depth++
			b.WriteByte(' ')
		case r == ')':
			depth--
		case depth == 0:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// parenList returns the comma-separated names inside the first parentheses of s.
func parenList(s string) []string {
	open, end := strings.Index(s, "("), strings.Index(s, ")")
	if open < 0 || end < open {
		return nil
	}
	var names []string
	for _, n := range strings.Split(s[open+1:end], ",") {
		names = append(names, strings.TrimSpace(n))
	}
	return names
}

func (s *schema) alterTable(rest string) error {
	rest = strings.TrimPrefix(rest, "if exists ")
	rest = strings.TrimPrefix(rest, "only ")
	name, actions, _ := strings.Cut(rest, " ")
	t, ok := s.tables[name]
	if !ok {
		return fmt.Errorf("alter of unknown table %s", name)
	}
	for _, action := range splitTopLevel(actions, ',') {
		if err := t.alter(action); err != nil {
			return err
		}
	}
	return nil
}

// alter applies one alter table action.
func (t *table) alter(action string) error {
	f := strings.Fields(action)
	switch {
	case len(f) > 2 && f[0] == "add" && f[1] == "column":
		return t.addColumn(strings.TrimPrefix(strings.Join(f[2:], " "), "if not exists "))
	case len(f) > 2 && f[0] == "add" && f[1] == "primary" && f[2] == "key":
		t.PrimaryKey = parenList(action)
	case len(f) > 3 && f[0] == "add" && f[1] == "constraint":
		return t.addItem(strings.Join(f[1:], " "))
	case len(f) > 1 && f[0] == "alter" && f[1] == "column":
		// Checks and defaults don't change columns or keys.
	case len(f) == 5 && f[0] == "rename" && f[1] == "column" && f[3] == "to":
		t.rename(f[2], f[4])
	case len(f) > 2 && f[0] == "drop" && f[1] == "column":
		t.drop(droppedName(f))
	case len(f) > 2 && f[0] == "drop" && f[1] == "constraint":
		if droppedName(f) == t.Name+"_pkey" {
			t.PrimaryKey = nil
		}
	default:
		return fmt.Errorf("unsupported alter table action %q", action)
	}
	return nil
}

// droppedName returns the object name of "drop column [if exists] x [cascade|restrict]".
func droppedName(f []string) string {
	if last := f[len(f)-1]; last == "cascade" || last == "restrict" {
		f = f[:len(f)-1]
	}
	return f[len(f)-1]
}

func (t *table) rename(from, to string) {
	for _, c := range t.Columns {
		if c.Name == from {
			c.Name = to
		}
	}
	renameIn(t.PrimaryKey, from, to)
	for _, u := range t.Uniques {
		renameIn(u, from, to)
	}
}

func renameIn(names []string, from, to string) {
	for i, n := range names {
		if n == from {
			names[i] = to
		}
	}
}

// drop removes a column and, like Postgres, every key that used it.
func (t *table) drop(name string) {
	t.Columns = slices.DeleteFunc(t.Columns, func(c *column) bool { return c.Name == name })
	if slices.Contains(t.PrimaryKey, name) {
		t.PrimaryKey = nil
	}
	t.Uniques = slices.DeleteFunc(t.Uniques, func(u []string) bool { return slices.Contains(u, name) })
}
