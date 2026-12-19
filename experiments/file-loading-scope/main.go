package main

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/podhmo/minigo"
	"github.com/podhmo/minigo/runtime"
)

type result struct {
	Scenario   string   `json:"scenario"`
	Mode       string   `json:"mode"`
	OK         bool     `json:"ok"`
	Error      string   `json:"error,omitempty"`
	Effect     bool     `json:"effect"`
	Tasks      []string `json:"tasks,omitempty"`
	FileCount  int      `json:"file_count"`
	Unexpected string   `json:"unexpected,omitempty"`
}

func main() {
	var results []result
	results = append(results, collisionScenario()...)
	results = append(results, initEffectScenario()...)
	results = append(results, taskListPollutionScenario()...)
	results = append(results, helperScenario()...)

	failed := false
	enc := json.NewEncoder(os.Stdout)
	for _, r := range results {
		if r.Unexpected != "" {
			failed = true
		}
		if err := enc.Encode(r); err != nil {
			fmt.Fprintf(os.Stderr, "encode result: %v\n", err)
			os.Exit(1)
		}
	}
	if failed {
		os.Exit(1)
	}
}

func collisionScenario() []result {
	dir, taskfile := writeFixture("collision", map[string]string{
		"Taskfile.go": `//go:build task

package main

func Duplicate() {}
func Task() {}
`,
		"app.go": `package main

func Duplicate() {}
`,
	})
	dirResult := executeDirScope(dir, taskfile)
	dirResult.Scenario = "duplicate-symbol"
	expect(&dirResult, !dirResult.OK, "LoadDirScope accepted duplicate top-level symbols")

	explicitResult := executeExplicit(dir, []string{taskfile})
	explicitResult.Scenario = "duplicate-symbol"
	expect(&explicitResult, explicitResult.OK, "explicit file set was rejected: "+explicitResult.Error)
	return []result{dirResult, explicitResult}
}

func initEffectScenario() []result {
	dir, taskfile := writeFixture("init-effect", map[string]string{
		"Taskfile.go": `//go:build task

package main

func Task() {}
`,
		"windows_only.go": `//go:build windows

package main

import "os"

func init() {
	_ = os.WriteFile("windows-init-ran", []byte("yes\n"), 0644)
}
`,
	})
	dirResult := executeDirScope(dir, taskfile)
	dirResult.Scenario = "tagged-init-effect"
	dirResult.Effect = exists(filepath.Join(dir, "windows-init-ran"))
	expect(&dirResult, dirResult.OK && dirResult.Effect, "LoadDirScope did not run the windows-tagged sibling init")

	dir2, taskfile2 := writeFixture("init-effect-explicit", map[string]string{
		"Taskfile.go": `//go:build task

package main

func Task() {}
`,
		"windows_only.go": `//go:build windows

package main

import "os"

func init() {
	_ = os.WriteFile("windows-init-ran", []byte("yes\n"), 0644)
}
`,
	})
	explicitResult := executeExplicit(dir2, []string{taskfile2})
	explicitResult.Scenario = "tagged-init-effect"
	explicitResult.Effect = exists(filepath.Join(dir2, "windows-init-ran"))
	expect(&explicitResult, explicitResult.OK && !explicitResult.Effect, "explicit file set ran an unlisted sibling init")
	return []result{dirResult, explicitResult}
}

func taskListPollutionScenario() []result {
	dir, taskfile := writeFixture("task-list-pollution", map[string]string{
		"Taskfile.go": `//go:build task

package main

func Task() {}
`,
		"app.go": `package main

func Serve() {}
func helper() {}
`,
	})
	dirResult := listDirScope(dir, taskfile)
	dirResult.Scenario = "task-list-pollution"
	expect(&dirResult, contains(dirResult.Tasks, "Serve"), "LoadDirScope did not expose the unrelated exported application function")

	explicitResult := listExplicit([]string{taskfile})
	explicitResult.Scenario = "task-list-pollution"
	expect(&explicitResult, !contains(explicitResult.Tasks, "Serve") && contains(explicitResult.Tasks, "Task"), "explicit file set included an unlisted application function")
	return []result{dirResult, explicitResult}
}

func helperScenario() []result {
	files := map[string]string{
		"Taskfile.go": `//go:build task

package main

func Task() { helper() }
`,
		"task_helpers.go": `//go:build task

package main

func helper() {}
`,
	}
	dir, taskfile := writeFixture("helper", files)
	dirResult := executeDirScope(dir, taskfile)
	dirResult.Scenario = "helper-resolution"
	dirResult.Mode = "dirscope-auto-sibling"
	expect(&dirResult, dirResult.OK, "LoadDirScope did not resolve the automatic sibling helper: "+dirResult.Error)

	singleResult := executeExplicit(dir, []string{taskfile})
	singleResult.Scenario = "helper-resolution"
	singleResult.Mode = "explicit-single-file"
	expect(&singleResult, !singleResult.OK, "explicit single-file execution unexpectedly resolved the unlisted helper")

	pairResult := executeExplicit(dir, []string{taskfile, filepath.Join(dir, "task_helpers.go")})
	pairResult.Scenario = "helper-resolution"
	pairResult.Mode = "explicit-file-set"
	expect(&pairResult, pairResult.OK, "explicit file set did not resolve the listed helper: "+pairResult.Error)
	return []result{dirResult, singleResult, pairResult}
}

func executeDirScope(dir, taskfile string) result {
	r := result{Mode: "dirscope-auto-sibling", FileCount: countGoFiles(dir)}
	e := newEngine(dir)
	pkg, err := e.LoadDirScope(context.Background(), taskfile)
	if err == nil {
		_, err = e.Call(context.Background(), pkg, "Task")
	}
	r.OK = err == nil
	r.Error = cleanError(err, dir)
	return r
}

func executeExplicit(dir string, files []string) result {
	mode := "explicit-file-set"
	if len(files) == 1 {
		mode = "explicit-single-file"
	}
	r := result{Mode: mode, FileCount: len(files)}
	e := newEngine(dir)
	_, err := e.RunFiles(context.Background(), files, "Task")
	r.OK = err == nil
	r.Error = cleanError(err, dir)
	return r
}

func listDirScope(dir, taskfile string) result {
	r := result{Mode: "dirscope-auto-sibling", FileCount: countGoFiles(dir)}
	e := newEngine(dir)
	pkg, err := e.LoadDirScope(context.Background(), taskfile)
	if err != nil {
		r.Error = cleanError(err, dir)
		return r
	}
	r.OK = true
	for _, name := range runtime.IndexFuncNames(pkg.Index) {
		if ast.IsExported(name) {
			r.Tasks = append(r.Tasks, name)
		}
	}
	sort.Strings(r.Tasks)
	return r
}

func listExplicit(files []string) result {
	mode := "explicit-file-set"
	if len(files) == 1 {
		mode = "explicit-single-file"
	}
	r := result{Mode: mode, FileCount: len(files), OK: true}
	fset := token.NewFileSet()
	for _, file := range files {
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			r.OK = false
			r.Error = err.Error()
			return r
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if ok && fn.Recv == nil && ast.IsExported(fn.Name.Name) {
				r.Tasks = append(r.Tasks, fn.Name.Name)
			}
		}
	}
	sort.Strings(r.Tasks)
	return r
}

func newEngine(dir string) *minigo.Engine {
	return minigo.NewEngine(dir,
		minigo.WithWorkingDir(dir),
		minigo.WithOutput(io.Discard),
	)
}

func writeFixture(slug string, files map[string]string) (dir, taskfile string) {
	dir, err := os.MkdirTemp("", "zuru-file-scope-"+slug+"-")
	must(err)
	files["go.mod"] = "module fixture\n\ngo 1.27.0\n"
	for name, src := range files {
		must(os.WriteFile(filepath.Join(dir, name), []byte(src), 0644))
	}
	return dir, filepath.Join(dir, "Taskfile.go")
}

func countGoFiles(dir string) int {
	matches, err := filepath.Glob(filepath.Join(dir, "*.go"))
	must(err)
	return len(matches)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func cleanError(err error, dir string) string {
	if err == nil {
		return ""
	}
	return strings.ReplaceAll(err.Error(), dir, "$DIR")
}

func expect(r *result, ok bool, message string) {
	if !ok {
		r.Unexpected = message
	}
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}
