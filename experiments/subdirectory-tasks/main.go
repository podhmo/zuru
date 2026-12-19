package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/podhmo/minigo"
)

type result struct {
	Scenario   string `json:"scenario"`
	OK         bool   `json:"ok"`
	Output     string `json:"output,omitempty"`
	Error      string `json:"error,omitempty"`
	Unexpected string `json:"unexpected,omitempty"`
}

func main() {
	root := writeFixture()
	var results []result
	results = append(results, sameModuleImport(root))
	results = append(results, sameModuleSubdirRunFile(root))
	results = append(results, crossDirectoryFileList(root))
	results = append(results, nestedModuleFromRootEngine(root))
	results = append(results, nestedModuleImportFromRootEngine(root))
	results = append(results, nestedModuleImportSeparateEngine(root))
	results = append(results, nestedModuleDirRefFromRootEngine(root))
	results = append(results, nestedModuleSeparateEngine(root))
	results = append(results, packageRefCall(root))

	failed := false
	enc := json.NewEncoder(os.Stdout)
	for _, r := range results {
		if r.Unexpected != "" {
			failed = true
		}
		if err := enc.Encode(r); err != nil {
			fatal(err)
		}
	}
	if failed {
		os.Exit(1)
	}
}

func writeFixture() string {
	root, err := os.MkdirTemp("", "zuru-subdirectory-tasks-")
	fatal(err)
	write(root, "go.mod", "module fixture.test/root\n\ngo 1.27.0\n")
	write(root, "Taskfile.go", `package main

import (
	"fmt"

	"fixture.test/root/subtasks"
)

func Task() {
	fmt.Println("root:" + subtasks.Build())
}
`)
	write(root, "subtasks/tasks.go", `package subtasks

func Build() string { return "sub-build" }
`)
	write(root, "subdir/Taskfile.go", `package main

import "fmt"

func Task() { fmt.Println("subdir-task") }
`)
	write(root, "nested/go.mod", "module fixture.test/nested\n\ngo 1.27.0\n")
	write(root, "nested/Taskfile.go", `package main

import "fmt"

func Task() { fmt.Println("nested-task") }
`)
	write(root, "nested/ImportTaskfile.go", `package main

import (
	"fmt"

	"fixture.test/nested/nestedtasks"
)

func Task() { fmt.Println("nested-import:" + nestedtasks.Value()) }
`)
	write(root, "nested/nestedtasks/tasks.go", `package nestedtasks

func Value() string { return "ok" }
`)
	write(root, "listroot/a.go", `package main

func Task() {}
`)
	write(root, "listroot/sub/b.go", `package main

func Helper() {}
`)
	return root
}

func sameModuleImport(root string) result {
	var out bytes.Buffer
	e := newEngine(root, &out)
	_, err := e.RunFile(context.Background(), filepath.Join(root, "Taskfile.go"), "Task")
	r := result{Scenario: "same-module-import", OK: err == nil, Output: out.String(), Error: cleanError(err, root)}
	expect(&r, r.OK && r.Output == "root:sub-build\n", "same-module import did not execute")
	return r
}

func sameModuleSubdirRunFile(root string) result {
	var out bytes.Buffer
	e := newEngine(root, &out)
	_, err := e.RunFile(context.Background(), filepath.Join(root, "subdir", "Taskfile.go"), "Task")
	r := result{Scenario: "same-module-subdir-runfile", OK: err == nil, Output: out.String(), Error: cleanError(err, root)}
	expect(&r, r.OK && r.Output == "subdir-task\n", "RunFile could not execute a same-module subdirectory file")
	return r
}

func crossDirectoryFileList(root string) result {
	var out bytes.Buffer
	e := newEngine(root, &out)
	files := []string{
		filepath.Join(root, "listroot", "a.go"),
		filepath.Join(root, "listroot", "sub", "b.go"),
	}
	_, err := e.RunFiles(context.Background(), files, "Task")
	r := result{Scenario: "cross-directory-file-list", OK: err == nil, Output: out.String(), Error: cleanError(err, root)}
	expect(&r, !r.OK, "RunFiles accepted files from different directories")
	return r
}

func nestedModuleFromRootEngine(root string) result {
	var out bytes.Buffer
	e := newEngine(root, &out)
	_, err := e.RunFile(context.Background(), filepath.Join(root, "nested", "Taskfile.go"), "Task")
	r := result{Scenario: "nested-module-from-root-engine", OK: err == nil, Output: out.String(), Error: cleanError(err, root)}
	expect(&r, r.OK && r.Output == "nested-task\n", "root engine did not execute a nested-module named file")
	return r
}

func nestedModuleImportFromRootEngine(root string) result {
	var out bytes.Buffer
	e := newEngine(root, &out)
	_, err := e.RunFile(context.Background(), filepath.Join(root, "nested", "ImportTaskfile.go"), "Task")
	r := result{Scenario: "nested-module-import-from-root-engine", OK: err == nil, Output: out.String(), Error: cleanError(err, root)}
	expect(&r, !r.OK, "root engine unexpectedly resolved a nested-module import")
	return r
}

func nestedModuleImportSeparateEngine(root string) result {
	nested := filepath.Join(root, "nested")
	var out bytes.Buffer
	e := newEngine(nested, &out)
	_, err := e.RunFile(context.Background(), filepath.Join(nested, "ImportTaskfile.go"), "Task")
	r := result{Scenario: "nested-module-import-separate-engine", OK: err == nil, Output: out.String(), Error: cleanError(err, root)}
	expect(&r, r.OK && r.Output == "nested-import:ok\n", "separate engine did not resolve a nested-module import")
	return r
}

func nestedModuleDirRefFromRootEngine(root string) result {
	var out bytes.Buffer
	e := newEngine(root, &out)
	_, err := e.Run(context.Background(), filepath.Join(root, "nested"), "Task")
	r := result{Scenario: "nested-module-dir-ref-from-root-engine", OK: err == nil, Output: out.String(), Error: cleanError(err, root)}
	expect(&r, !r.OK, "root engine unexpectedly accepted a nested-module directory ref")
	return r
}

func nestedModuleSeparateEngine(root string) result {
	nested := filepath.Join(root, "nested")
	var out bytes.Buffer
	e := newEngine(nested, &out)
	_, err := e.RunFile(context.Background(), filepath.Join(nested, "Taskfile.go"), "Task")
	r := result{Scenario: "nested-module-separate-engine", OK: err == nil, Output: out.String(), Error: cleanError(err, root)}
	expect(&r, r.OK && r.Output == "nested-task\n", "separate nested-module engine did not execute")
	return r
}

func packageRefCall(root string) result {
	var out bytes.Buffer
	e := newEngine(root, &out)
	pkg, err := e.Package(context.Background(), "fixture.test/root/subtasks")
	if err == nil {
		_, err = e.Call(context.Background(), pkg, "Build")
	}
	r := result{Scenario: "same-module-package-ref", OK: err == nil, Output: out.String(), Error: cleanError(err, root)}
	expect(&r, r.OK, "package ref did not load/call")
	return r
}

func newEngine(dir string, out *bytes.Buffer) *minigo.Engine {
	return minigo.NewEngine(dir,
		minigo.WithWorkingDir(dir),
		minigo.WithOutput(out),
	)
}

func write(root, name, src string) {
	path := filepath.Join(root, name)
	fatal(os.MkdirAll(filepath.Dir(path), 0755))
	fatal(os.WriteFile(path, []byte(src), 0644))
}

func cleanError(err error, root string) string {
	if err == nil {
		return ""
	}
	return strings.ReplaceAll(err.Error(), root, "$ROOT")
}

func expect(r *result, ok bool, message string) {
	if !ok {
		r.Unexpected = message
	}
}

func fatal(err error) {
	if err != nil {
		panic(err)
	}
}
