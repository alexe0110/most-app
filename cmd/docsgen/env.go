package main

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// configFile is where the application reads its environment.
const configFile = "internal/platform/config/config.go"

// envVar is one environment variable read by config.Load. Default values are
// deliberately not kept: the docs are public and say only whether one exists.
type envVar struct {
	Key         string
	Required    string
	HasDefault  bool
	Description string
}

func renderEnvDoc(_ context.Context, root string) (string, error) {
	src, err := os.ReadFile(filepath.Join(root, configFile))
	if err != nil {
		return "", fmt.Errorf("read config: %w", err)
	}
	vars, err := parseEnv(string(src))
	if err != nil {
		return "", err
	}
	return renderEnv(vars), nil
}

func renderEnv(vars []envVar) string {
	var b strings.Builder
	b.WriteString("# Переменные окружения\n\n")
	fmt.Fprintf(&b, "Что читает `config.Load` (`%s`). Значения по умолчанию не выводятся — только есть ли они.\n\n", configFile)
	b.WriteString("| Переменная | Обязательна | По умолчанию | Описание |\n|---|---|---|---|\n")
	for _, v := range vars {
		def := "—"
		if v.HasDefault {
			def = "есть"
		}
		fmt.Fprintf(&b, "| `%s` | %s | %s | %s |\n", v.Key, cell(v.Required), def, cell(v.Description))
	}
	return b.String()
}

// parseEnv finds the env keys behind the Config fields set in Load, the field
// comments and the requirements stated by validate. A field comment that speaks
// of a default is an error: it would print the value into the public docs.
func parseEnv(src string) ([]envVar, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, configFile, src, parser.ParseComments)
	if err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	load, validate := funcDecl(f, "Load"), funcDecl(f, "validate")
	if load == nil || validate == nil {
		return nil, fmt.Errorf("config: Load or validate not found")
	}
	comments := fieldComments(f, "Config")
	required := requirements(validate)
	locals := localAssignments(load)

	var vars []envVar
	ast.Inspect(load.Body, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok || !isIdent(lit.Type, "Config") {
			return true
		}
		for _, elt := range lit.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			field, _ := kv.Key.(*ast.Ident)
			value := kv.Value
			if id, ok := value.(*ast.Ident); ok && locals[id.Name] != nil {
				value = locals[id.Name]
			}
			key, hasDefault, found := envCall(value)
			if !found || field == nil {
				continue
			}
			req := required[key]
			if req == "" {
				req = "нет"
			}
			vars = append(vars, envVar{Key: key, HasDefault: hasDefault, Required: req, Description: comments[field.Name]})
		}
		return false
	})
	sort.Slice(vars, func(i, j int) bool { return vars[i].Key < vars[j].Key })
	for _, v := range vars {
		if strings.Contains(strings.ToLower(v.Description), "default") {
			return nil, fmt.Errorf("config: the comment of %s mentions a default; keep default values out of it", v.Key)
		}
	}
	return vars, nil
}

func funcDecl(f *ast.File, name string) *ast.FuncDecl {
	for _, d := range f.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Name.Name == name {
			return fn
		}
	}
	return nil
}

func isIdent(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == name
}

// fieldComments maps the fields of struct typeName to their line comment, or
// to their doc comment when there is no line comment.
func fieldComments(f *ast.File, typeName string) map[string]string {
	out := map[string]string{}
	ast.Inspect(f, func(n ast.Node) bool {
		spec, ok := n.(*ast.TypeSpec)
		if !ok || spec.Name.Name != typeName {
			return true
		}
		st, ok := spec.Type.(*ast.StructType)
		if !ok {
			return false
		}
		for _, fld := range st.Fields.List {
			group := fld.Comment
			if group == nil {
				group = fld.Doc
			}
			text := strings.Join(strings.Fields(group.Text()), " ")
			for _, name := range fld.Names {
				out[name.Name] = text
			}
		}
		return false
	})
	return out
}

// localAssignments maps each variable assigned in fn to the call that produced
// it, so "env := getenv(...)" and "id, err := parse(os.Getenv(...))" resolve.
func localAssignments(fn *ast.FuncDecl) map[string]ast.Expr {
	out := map[string]ast.Expr{}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		as, ok := n.(*ast.AssignStmt)
		if !ok || len(as.Rhs) == 0 {
			return true
		}
		for i, lhs := range as.Lhs {
			id, ok := lhs.(*ast.Ident)
			if !ok {
				continue
			}
			rhs := as.Rhs[0]
			if len(as.Rhs) == len(as.Lhs) {
				rhs = as.Rhs[i]
			}
			if _, _, found := envCall(rhs); found {
				out[id.Name] = rhs
			}
		}
		return true
	})
	return out
}

// envCall finds getenv("KEY", def) or os.Getenv("KEY") inside e.
func envCall(e ast.Expr) (key string, hasDefault, found bool) {
	ast.Inspect(e, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if found || !ok || len(call.Args) == 0 {
			return !found
		}
		isGetenv := isIdent(call.Fun, "getenv")
		isOsGetenv := isSelector(call.Fun, "os", "Getenv")
		if !isGetenv && !isOsGetenv {
			return true
		}
		if k, ok := stringLit(call.Args[0]); ok {
			key, hasDefault, found = k, isGetenv && len(call.Args) == 2, true
		}
		return false
	})
	return key, hasDefault, found
}

func isSelector(e ast.Expr, pkg, name string) bool {
	sel, ok := e.(*ast.SelectorExpr)
	return ok && isIdent(sel.X, pkg) && sel.Sel.Name == name
}

func stringLit(e ast.Expr) (string, bool) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(lit.Value)
	return s, err == nil
}

// requirements reads the "KEY: reason" errors of validate and maps every key
// to whether it is required. Keys validate says nothing about are optional.
func requirements(fn *ast.FuncDecl) map[string]string {
	out := map[string]string{}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 || !isSelector(call.Fun, "fmt", "Errorf") {
			return true
		}
		msg, ok := stringLit(call.Args[0])
		keys, reason, hasKeys := strings.Cut(msg, ":")
		if !ok || !hasKeys {
			return true
		}
		if req := requirement(strings.TrimSpace(reason)); req != "" {
			for _, k := range strings.Split(keys, ",") {
				out[strings.TrimSpace(k)] = req
			}
		}
		return true
	})
	return out
}

// requirement translates one validate reason; empty means it states no requirement.
func requirement(reason string) string {
	switch {
	case reason == "must not be empty":
		return "да"
	case reason == "set both or neither":
		return "парой (оба или ни одного)"
	case strings.HasPrefix(reason, "required when "):
		return "при " + strings.TrimPrefix(reason, "required when ")
	case strings.HasPrefix(reason, "required in "):
		return "в " + strings.TrimPrefix(reason, "required in ")
	case strings.HasPrefix(reason, "required"):
		return "только " + strings.TrimSpace(strings.TrimPrefix(reason, "required"))
	}
	return ""
}
