package main

import (
	"fmt"
	"slices"
	"strings"
)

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
	case len(f) > 3 && f[0] == "alter" && f[1] == "column":
		return t.alterColumn(f[2], f[3:])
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

// alterColumn applies "alter column name <action>": nullability and type are
// tracked, defaults don't show in the schema, anything else is unknown.
func (t *table) alterColumn(name string, f []string) error {
	i := slices.IndexFunc(t.Columns, func(c *column) bool { return c.Name == name })
	if i < 0 {
		return fmt.Errorf("alter of unknown column %s", name)
	}
	c := t.Columns[i]
	action := strings.Join(f, " ")
	switch {
	case action == "set not null":
		c.NotNull = true
	case action == "drop not null":
		c.NotNull = false
	case action == "drop default", strings.HasPrefix(action, "set default "):
	case len(f) > 1 && f[0] == "type":
		c.Type = typeName(f[1:])
	case len(f) > 3 && f[0] == "set" && f[1] == "data" && f[2] == "type":
		c.Type = typeName(f[3:])
	default:
		return fmt.Errorf("unsupported alter column action %q", action)
	}
	return nil
}

// typeName returns the type of "X [using ...]" the way addColumn records it:
// the first word, without a length or precision.
func typeName(f []string) string {
	t, _, _ := strings.Cut(f[0], "(")
	return t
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
