package runner

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/podhmo/zuru/internal/events"
)

type TaskParam = events.TaskParam
type TaskInfo = events.TaskInfo

type fileScan struct {
	Path        string
	Package     string
	Imports     []string
	Tasks       []TaskInfo
	PackageName string
}

func scanFiles(files []string) ([]fileScan, error) {
	scans := make([]fileScan, 0, len(files))
	seen := map[string]bool{}
	var dir, pkg string
	for _, file := range files {
		abs, err := filepath.Abs(file)
		if err != nil {
			return nil, err
		}
		if seen[abs] {
			continue
		}
		seen[abs] = true
		if dir == "" {
			dir = filepath.Dir(abs)
		} else if filepath.Dir(abs) != dir {
			return nil, fmt.Errorf("named files must all be in one directory: %s and %s", dir, filepath.Dir(abs))
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, abs, nil, parser.ParseComments)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", file, err)
		}
		if pkg == "" {
			pkg = f.Name.Name
		} else if f.Name.Name != pkg {
			return nil, fmt.Errorf("named files must be in one package: %s is %q, want %q", file, f.Name.Name, pkg)
		}
		s := fileScan{Path: abs, Package: f.Name.Name, PackageName: f.Name.Name}
		for _, im := range f.Imports {
			path, err := strconv.Unquote(im.Path.Value)
			if err != nil {
				return nil, fmt.Errorf("parse import in %s: %w", file, err)
			}
			s.Imports = append(s.Imports, path)
		}
		for _, decl := range f.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Recv != nil || !ast.IsExported(fd.Name.Name) {
				continue
			}
			params, ok := taskShape(fd.Type)
			if !ok {
				continue
			}
			doc := ""
			if fd.Doc != nil {
				doc, _, _ = strings.Cut(fd.Doc.Text(), "\n")
				doc = strings.TrimSpace(doc)
			}
			s.Tasks = append(s.Tasks, TaskInfo{Name: fd.Name.Name, Params: params, ParamsSchema: events.TaskParamsSchema(params), Doc: doc, File: filepath.Base(abs)})
		}
		scans = append(scans, s)
	}
	return scans, nil
}

func discoverTasks(scans []fileScan) []TaskInfo {
	var out []TaskInfo
	for _, scan := range scans {
		out = append(out, scan.Tasks...)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func taskShape(ft *ast.FuncType) ([]TaskParam, bool) {
	if ft.TypeParams != nil && len(ft.TypeParams.List) > 0 {
		return nil, false
	}
	var params []TaskParam
	if ft.Params != nil {
		for fieldIndex, f := range ft.Params.List {
			typ, variadic, ok := taskParamType(f.Type)
			if !ok {
				return nil, false
			}
			if variadic && fieldIndex != len(ft.Params.List)-1 {
				return nil, false
			}
			if len(f.Names) == 0 {
				params = append(params, TaskParam{Type: typ, Variadic: variadic})
				continue
			}
			for _, n := range f.Names {
				params = append(params, TaskParam{Name: n.Name, Type: typ, Variadic: variadic})
			}
		}
	}
	if ft.Results != nil {
		nres := 0
		for _, f := range ft.Results.List {
			if len(f.Names) == 0 {
				nres++
			} else {
				nres += len(f.Names)
			}
		}
		if nres != 1 || len(ft.Results.List) != 1 {
			return nil, false
		}
		id, ok := ft.Results.List[0].Type.(*ast.Ident)
		if !ok || id.Name != "error" {
			return nil, false
		}
	}
	uniqueTaskParamNames(params)
	return params, true
}

func uniqueTaskParamNames(params []TaskParam) {
	blankCount := 0
	for _, param := range params {
		if param.Name == "_" {
			blankCount++
		}
	}
	explicitFirst := map[string]int{}
	used := map[string]bool{}
	for i, param := range params {
		if !isExplicitTaskParamName(param.Name, blankCount) {
			continue
		}
		if _, ok := explicitFirst[param.Name]; !ok {
			explicitFirst[param.Name] = i
			used[param.Name] = true
		}
	}
	for i := range params {
		name := params[i].Name
		if isExplicitTaskParamName(name, blankCount) && explicitFirst[name] == i {
			continue
		}
		base := fmt.Sprintf("arg%d", i+1)
		candidate := base
		for suffix := 2; used[candidate]; suffix++ {
			candidate = fmt.Sprintf("%s_%d", base, suffix)
		}
		params[i].Name = candidate
		used[candidate] = true
	}
}

func isExplicitTaskParamName(name string, blankCount int) bool {
	if name == "" {
		return false
	}
	return name != "_" || blankCount == 1
}

func taskParamType(expr ast.Expr) (typ string, variadic bool, ok bool) {
	if ell, isEllipsis := expr.(*ast.Ellipsis); isEllipsis {
		id, isIdent := ell.Elt.(*ast.Ident)
		if isIdent && id.Name == "string" {
			return "string", true, true
		}
		return "", false, false
	}
	if id, isIdent := expr.(*ast.Ident); isIdent {
		switch id.Name {
		case "string", "bool", "int":
			return id.Name, false, true
		}
		return "", false, false
	}
	if arr, isArray := expr.(*ast.ArrayType); isArray && arr.Len == nil {
		if id, isIdent := arr.Elt.(*ast.Ident); isIdent && id.Name == "string" {
			return "[]string", false, true
		}
	}
	return "", false, false
}
