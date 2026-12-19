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
)

type TaskInfo struct {
	Name   string   `json:"name"`
	Params []string `json:"params"`
	Doc    string   `json:"doc,omitempty"`
	File   string   `json:"file,omitempty"`
}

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
			s.Tasks = append(s.Tasks, TaskInfo{Name: fd.Name.Name, Params: params, Doc: doc, File: filepath.Base(abs)})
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

func taskShape(ft *ast.FuncType) ([]string, bool) {
	if ft.TypeParams != nil && len(ft.TypeParams.List) > 0 {
		return nil, false
	}
	var names []string
	if ft.Params != nil {
		for _, f := range ft.Params.List {
			id, ok := f.Type.(*ast.Ident)
			if !ok || id.Name != "string" {
				return nil, false
			}
			if len(f.Names) == 0 {
				names = append(names, "arg")
			}
			for _, n := range f.Names {
				names = append(names, n.Name)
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
		if nres != 1 {
			return nil, false
		}
		id, ok := ft.Results.List[0].Type.(*ast.Ident)
		if !ok || id.Name != "error" {
			return nil, false
		}
	}
	return names, true
}
