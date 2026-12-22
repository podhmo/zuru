package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type summary struct {
	FilesScanned                      int `json:"files_scanned"`
	ExportedTasksScanned              int `json:"exported_tasks_scanned"`
	DependencyTasks                   int `json:"dependency_tasks"`
	DependencyDeclarations            int `json:"dependency_declarations"`
	LeadingDependencyDeclarations     int `json:"leading_dependency_declarations"`
	LateDependencyDeclarations        int `json:"late_dependency_declarations"`
	ControlFlowDependencyDeclarations int `json:"control_flow_dependency_declarations"`
	FrontLoadedDependencyTasks        int `json:"front_loaded_dependency_tasks"`
	RepeatedDeclarationTasks          int `json:"repeated_declaration_tasks"`
}

type taskScan struct {
	Example                     string `json:"example"`
	Task                        string `json:"task"`
	DependencyDeclarations      int    `json:"dependency_declarations"`
	LeadingDeclarations         int    `json:"leading_declarations"`
	LateDeclarations            int    `json:"late_declarations"`
	ControlFlowDeclarations     int    `json:"control_flow_declarations"`
	FrontLoaded                 bool   `json:"front_loaded"`
	RepeatedLeadingDeclarations bool   `json:"repeated_leading_declarations"`
}

type result struct {
	Summary           summary            `json:"summary"`
	Tasks             []taskScan         `json:"tasks"`
	UnwindComparisons []unwindCaseResult `json:"unwind_comparisons"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	root := "../.."
	if len(os.Args) > 1 {
		root = os.Args[1]
	}
	examplesRoot := filepath.Join(root, "examples")
	var files []string
	err := filepath.WalkDir(examplesRoot, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if entry.Name() == "Taskfile.go" {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return err
	}
	sort.Strings(files)

	out := result{}
	for _, file := range files {
		scans, exported, err := scanFile(root, examplesRoot, file)
		if err != nil {
			return err
		}
		out.Summary.FilesScanned++
		out.Summary.ExportedTasksScanned += exported
		for _, scan := range scans {
			out.Tasks = append(out.Tasks, scan)
			out.Summary.DependencyTasks++
			out.Summary.DependencyDeclarations += scan.DependencyDeclarations
			out.Summary.LeadingDependencyDeclarations += scan.LeadingDeclarations
			out.Summary.LateDependencyDeclarations += scan.LateDeclarations
			out.Summary.ControlFlowDependencyDeclarations += scan.ControlFlowDeclarations
			if scan.FrontLoaded {
				out.Summary.FrontLoadedDependencyTasks++
			}
			if scan.RepeatedLeadingDeclarations {
				out.Summary.RepeatedDeclarationTasks++
			}
		}
	}
	unwind, err := measureUnwindPrototype()
	if err != nil {
		return err
	}
	out.UnwindComparisons = unwind
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}

func scanFile(repoRoot, examplesRoot, path string) ([]taskScan, int, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
	if err != nil {
		return nil, 0, fmt.Errorf("parse %s: %w", path, err)
	}
	aliases := taskAliases(file)
	exported := 0
	var scans []taskScan
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || !isTaskFunction(fn) || fn.Body == nil {
			continue
		}
		exported++
		scan := scanTask(fn, aliases)
		if scan.DependencyDeclarations == 0 {
			continue
		}
		scan.Example = exampleName(repoRoot, examplesRoot, path)
		scan.Task = fn.Name.Name
		scans = append(scans, scan)
	}
	return scans, exported, nil
}

func isTaskFunction(fn *ast.FuncDecl) bool {
	if fn.Recv != nil || !ast.IsExported(fn.Name.Name) {
		return false
	}
	if fn.Type.Results == nil || len(fn.Type.Results.List) == 0 {
		return true
	}
	if len(fn.Type.Results.List) != 1 {
		return false
	}
	ident, ok := fn.Type.Results.List[0].Type.(*ast.Ident)
	return ok && ident.Name == "error"
}

func taskAliases(file *ast.File) map[string]bool {
	aliases := map[string]bool{}
	for _, spec := range file.Imports {
		path := strings.Trim(spec.Path.Value, `"`)
		if path != "github.com/podhmo/zuru/task" {
			continue
		}
		if spec.Name != nil {
			aliases[spec.Name.Name] = true
		} else {
			aliases["task"] = true
		}
	}
	return aliases
}

func scanTask(fn *ast.FuncDecl, aliases map[string]bool) taskScan {
	seenNonDependency := false
	scan := taskScan{}
	for _, stmt := range fn.Body.List {
		calls := countDependencyCalls(stmt, aliases)
		direct := isDirectDependencyStatement(stmt, aliases)
		nested := calls > 0 && !direct
		if calls == 0 {
			seenNonDependency = true
			continue
		}
		scan.DependencyDeclarations += calls
		if nested {
			scan.ControlFlowDeclarations += calls
			seenNonDependency = true
			continue
		}
		if seenNonDependency {
			scan.LateDeclarations += calls
			continue
		}
		scan.LeadingDeclarations += calls
	}
	scan.FrontLoaded = scan.DependencyDeclarations > 0 && scan.DependencyDeclarations == scan.LeadingDeclarations
	scan.RepeatedLeadingDeclarations = scan.LeadingDeclarations > 1
	return scan
}

func countDependencyCalls(node ast.Node, aliases map[string]bool) int {
	count := 0
	ast.Inspect(node, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if ok && isDependencyCall(call, aliases) {
			count++
		}
		return true
	})
	return count
}

func isDirectDependencyStatement(stmt ast.Stmt, aliases map[string]bool) bool {
	expr, ok := stmt.(*ast.ExprStmt)
	if !ok {
		return false
	}
	call, ok := expr.X.(*ast.CallExpr)
	return ok && isDependencyCall(call, aliases)
}

func isDependencyCall(call *ast.CallExpr, aliases map[string]bool) bool {
	selector, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || (selector.Sel.Name != "Deps" && selector.Sel.Name != "SerialDeps") {
		return false
	}
	ident, ok := selector.X.(*ast.Ident)
	return ok && aliases[ident.Name]
}

func exampleName(repoRoot, examplesRoot, path string) string {
	rel, err := filepath.Rel(examplesRoot, filepath.Dir(path))
	if err != nil {
		return filepath.Dir(path)
	}
	if filepath.Dir(path) == examplesRoot {
		rel = "."
	}
	if filepath.IsAbs(rel) || strings.HasPrefix(rel, "..") {
		if abs, err := filepath.Rel(repoRoot, filepath.Dir(path)); err == nil {
			return abs
		}
	}
	return filepath.ToSlash(rel)
}
