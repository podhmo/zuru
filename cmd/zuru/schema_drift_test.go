package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	zuruevents "github.com/podhmo/zuru/internal/events"
)

func TestEmitterEventTypesMatchSchemaRegistry(t *testing.T) {
	registered := zuruevents.EventTypes()
	emitted := scanEmittedEventTypes(t)

	registeredSet := map[string]bool{}
	for _, typ := range registered {
		registeredSet[typ] = true
	}
	var unregistered []string
	for typ := range emitted {
		if !registeredSet[typ] {
			unregistered = append(unregistered, typ)
		}
	}
	var unemitted []string
	for _, typ := range registered {
		if !emitted[typ] {
			unemitted = append(unemitted, typ)
		}
	}
	if len(unregistered) != 0 || len(unemitted) != 0 {
		sort.Strings(unregistered)
		sort.Strings(unemitted)
		t.Fatalf("emitter/schema registry drift: unregistered emissions=%v registered but never emitted=%v", unregistered, unemitted)
	}
}

func scanEmittedEventTypes(t *testing.T) map[string]bool {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, dir := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() {
				return nil
			}
			name := entry.Name()
			if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				return nil
			}
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(file, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok || len(call.Args) == 0 {
					return true
				}
				selector, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				switch selector.Sel.Name {
				case "Emit", "EmitContext", "EmitContextWithMirrorErrorHandler":
				default:
					return true
				}
				arg := call.Args[0]
				if lit, ok := arg.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					typ, err := strconv.Unquote(lit.Value)
					if err == nil {
						out[typ] = true
					}
					return true
				}
				if binary, ok := arg.(*ast.BinaryExpr); ok && binary.Op == token.ADD {
					if lit, ok := binary.X.(*ast.BasicLit); ok && lit.Kind == token.STRING {
						prefix, err := strconv.Unquote(lit.Value)
						if err == nil {
							for _, typ := range zuruevents.EventTypes() {
								if strings.HasPrefix(typ, prefix) {
									out[typ] = true
								}
							}
						}
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}
