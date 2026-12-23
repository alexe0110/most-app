package main

import (
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"path/filepath"
	"strings"
)

// botCommand is one entry of a bot's command menu.
type botCommand struct {
	Command, Description string
}

func renderCommandsDoc(root string) (string, error) {
	var b strings.Builder
	b.WriteString("# Команды ботов\n\n")
	b.WriteString("Меню команд из `telegram.Commands()` каждого бота, в порядке меню.\n")
	for _, bot := range bots() {
		cmds, err := readCommands(filepath.Join(root, bot.TelegramDir))
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "\n## %s\n\nКоманды вне меню описаны в [`docs/%[2]s`](../%[2]s).\n\n%s",
			bot.Title, bot.ProductDoc, renderCommands(cmds))
	}
	return b.String(), nil
}

func renderCommands(cmds []botCommand) string {
	var b strings.Builder
	b.WriteString("| Команда | Описание |\n|---|---|\n")
	for _, c := range cmds {
		fmt.Fprintf(&b, "| `/%s` | %s |\n", c.Command, cell(c.Description))
	}
	return b.String()
}

// readCommands reads the menu that func Commands() of the package in dir returns.
// It parses the source instead of importing the package, so docsgen compiles
// whatever state the bots are in. Only a literal list of strings is understood;
// anything else is an error, so no command silently drops out of the docs.
func readCommands(dir string) ([]botCommand, error) {
	files, err := parseDir(dir)
	if err != nil {
		return nil, err // already names the file
	}
	cmds, err := parseCommands(files)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", dir, err)
	}
	return cmds, nil
}

func parseCommands(files []*ast.File) ([]botCommand, error) {
	fn := funcDecl(files, "", "Commands")
	if fn == nil {
		return nil, errors.New("func Commands() not found")
	}
	list := returnedCommands(fn)
	if list == nil {
		return nil, errors.New("func Commands() must be a single return of a []models.BotCommand literal")
	}
	if len(list.Elts) == 0 {
		return nil, errors.New("func Commands() returns no commands")
	}
	consts := stringConsts(files)
	cmds := make([]botCommand, 0, len(list.Elts))
	for i, elt := range list.Elts {
		cmd, err := parseCommand(elt, consts)
		if err != nil {
			return nil, fmt.Errorf("func Commands(), entry %d: %w", i+1, err)
		}
		cmds = append(cmds, cmd)
	}
	return cmds, nil
}

// returnedCommands returns the []models.BotCommand literal that is the whole
// body of fn, or nil when the body is anything else.
func returnedCommands(fn *ast.FuncDecl) *ast.CompositeLit {
	if fn.Body == nil || len(fn.Body.List) != 1 {
		return nil
	}
	ret, ok := fn.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return nil
	}
	list, ok := ret.Results[0].(*ast.CompositeLit)
	if !ok {
		return nil
	}
	if typ, ok := list.Type.(*ast.ArrayType); !ok || !isSelector(typ.Elt, "models", "BotCommand") {
		return nil
	}
	return list
}

func parseCommand(e ast.Expr, consts map[string]string) (botCommand, error) {
	lit, ok := e.(*ast.CompositeLit)
	if !ok {
		return botCommand{}, errors.New("not a {Command: ..., Description: ...} literal")
	}
	var cmd botCommand
	set := map[*string]bool{}
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			return botCommand{}, errors.New("fields must be keyed")
		}
		var field *string
		switch {
		case isIdent(kv.Key, "Command"):
			field = &cmd.Command
		case isIdent(kv.Key, "Description"):
			field = &cmd.Description
		default:
			return botCommand{}, errors.New("only the fields Command and Description are supported")
		}
		if set[field] {
			return botCommand{}, fmt.Errorf("field %s is set twice", kv.Key.(*ast.Ident).Name)
		}
		set[field] = true
		value, err := stringValue(kv.Value, consts)
		if err != nil {
			return botCommand{}, err
		}
		*field = value
	}
	return cmd, checkCommand(cmd)
}

// checkCommand rejects values that Telegram refuses or that would break the
// table row.
func checkCommand(cmd botCommand) error {
	switch {
	case cmd.Command == "" || cmd.Description == "":
		return errors.New("both Command and Description must be set")
	case strings.Trim(cmd.Command, "abcdefghijklmnopqrstuvwxyz0123456789_") != "":
		return errors.New("field Command may hold only a-z, 0-9 and _")
	case strings.ContainsAny(cmd.Description, "\r\n"):
		return errors.New("field Description must be a single line")
	}
	return nil
}

// stringValue resolves a string literal or the name of a constant in consts.
func stringValue(e ast.Expr, consts map[string]string) (string, error) {
	if s, ok := stringLit(e); ok {
		return s, nil
	}
	id, ok := e.(*ast.Ident)
	if !ok {
		return "", errors.New("a value is neither a string literal nor a constant")
	}
	s, ok := consts[id.Name]
	if !ok {
		return "", fmt.Errorf("%s is not a package-level constant set to a string literal", id.Name)
	}
	return s, nil
}

// stringConsts maps the package-level constants set to a string literal to their values.
func stringConsts(files []*ast.File) map[string]string {
	out := map[string]string{}
	for _, f := range files {
		for _, d := range f.Decls {
			gen, ok := d.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			for _, spec := range gen.Specs {
				addStringConsts(spec, out)
			}
		}
	}
	return out
}

func addStringConsts(spec ast.Spec, out map[string]string) {
	vs, ok := spec.(*ast.ValueSpec)
	if !ok {
		return
	}
	for i, value := range vs.Values {
		if s, ok := stringLit(value); ok && i < len(vs.Names) {
			out[vs.Names[i].Name] = s
		}
	}
}
