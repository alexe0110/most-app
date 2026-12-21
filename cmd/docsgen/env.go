package main

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// configDir holds the code that reads the environment.
const configDir = "internal/platform/config"

// envSpec is one bot's settings: its Load function, the struct it fills and
// the receiver types whose validate methods state the requirements.
type envSpec struct {
	Title, Load, Type string
	Validators        []string
}

// envSpecs are the bots of the series, in the order of the docs.
var envSpecs = []envSpec{
	{Title: "Most Files (`cmd/docsbot`)", Load: "Load", Type: "Config", Validators: []string{"Config", "common", "Migration"}},
	{Title: "Most Stickers (`cmd/stickerbot`)", Load: "LoadStickers", Type: "Stickers", Validators: []string{"Stickers", "common", "Migration"}},
}

// envVar is one environment variable read by a Load function. Default values
// are deliberately not kept: the docs are public and say only whether one exists.
type envVar struct {
	Key         string
	Required    string
	HasDefault  bool
	Description string
}

func renderEnvDoc(_ context.Context, root string) (string, error) {
	files, err := parseDir(filepath.Join(root, configDir))
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("# Переменные окружения\n\n")
	fmt.Fprintf(&b, "Что читают функции `Load*` пакета `%s`; у каждого бота свой сервис и своё окружение. "+
		"Значения по умолчанию не выводятся — только есть ли они.\n", configDir)
	for _, spec := range envSpecs {
		vars, err := parseEnvSpec(files, spec)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "\n## %s\n\nФункция `config.%s`.\n\n%s", spec.Title, spec.Load, renderEnv(vars))
	}
	return b.String(), nil
}

// parseDir parses the non-test Go files of dir.
func parseDir(dir string) ([]*ast.File, error) {
	names, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return nil, err
	}
	fset := token.NewFileSet()
	var files []*ast.File
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.ParseComments)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", name, err)
		}
		files = append(files, f)
	}
	return files, nil
}

func renderEnv(vars []envVar) string {
	var b strings.Builder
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

// parseEnv reads the Config of one source file, see parseEnvSpec.
func parseEnv(src string) ([]envVar, error) {
	f, err := parser.ParseFile(token.NewFileSet(), "config.go", src, parser.ParseComments)
	if err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	return parseEnvSpec([]*ast.File{f}, envSpecs[0])
}

// parseEnvSpec finds the env keys behind the struct fields set in the spec's
// Load, the field comments and the requirements stated by the validate methods.
// A field comment that speaks of a default is an error: it would print the
// value into the public docs.
func parseEnvSpec(files []*ast.File, spec envSpec) ([]envVar, error) {
	load := funcDecl(files, "", spec.Load)
	var validators []*ast.FuncDecl
	for _, recv := range spec.Validators {
		if fn := funcDecl(files, recv, "validate"); fn != nil {
			validators = append(validators, fn)
		}
	}
	if load == nil || len(validators) == 0 {
		return nil, fmt.Errorf("config: %s or %s.validate not found", spec.Load, spec.Type)
	}
	comments := fieldComments(files, spec.Type)
	required := map[string]string{}
	for _, fn := range validators {
		maps.Copy(required, requirements(fn))
	}
	locals := localAssignments(load)

	var vars []envVar
	ast.Inspect(load.Body, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok || !isIdent(lit.Type, spec.Type) {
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

// funcDecl finds a function (recv "") or a method of the receiver type recv.
func funcDecl(files []*ast.File, recv, name string) *ast.FuncDecl {
	for _, f := range files {
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if ok && fn.Name.Name == name && receiver(fn) == recv {
				return fn
			}
		}
	}
	return nil
}

func receiver(fn *ast.FuncDecl) string {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return ""
	}
	if id, ok := fn.Recv.List[0].Type.(*ast.Ident); ok {
		return id.Name
	}
	return "?"
}

func isIdent(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == name
}

// fieldComments maps the fields of struct typeName to their line comment, or
// to their doc comment when there is no line comment.
func fieldComments(files []*ast.File, typeName string) map[string]string {
	out := map[string]string{}
	for _, f := range files {
		fieldCommentsOf(f, typeName, out)
	}
	return out
}

func fieldCommentsOf(f *ast.File, typeName string, out map[string]string) {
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
