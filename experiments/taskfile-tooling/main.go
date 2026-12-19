package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type commandResult struct {
	Command string `json:"command"`
	Code    int    `json:"code"`
	Output  string `json:"output,omitempty"`
}

type outcome struct {
	Scenario   string          `json:"scenario"`
	OK         bool            `json:"ok"`
	Commands   []commandResult `json:"commands"`
	Unexpected string          `json:"unexpected,omitempty"`
}

func main() {
	results := []outcome{
		scenarioBuildTagLifecycle(),
		scenarioMissingZuruDependency(),
		scenarioDuplicateSymbol(),
		scenarioModuleLess(),
		scenarioGoplsBuildTags(),
	}
	failed := false
	enc := json.NewEncoder(os.Stdout)
	for _, r := range results {
		if r.Unexpected != "" {
			failed = true
		}
		if err := enc.Encode(r); err != nil {
			panic(err)
		}
	}
	if failed {
		os.Exit(1)
	}
}

func scenarioBuildTagLifecycle() outcome {
	dir := writeFixture(false, false)
	o := outcome{Scenario: "build-tag-lifecycle", OK: true}
	o.Commands = append(o.Commands, runGo(dir, "test", "./..."))
	o.Commands = append(o.Commands, runGo(dir, "build", "./..."))
	o.Commands = append(o.Commands, runGo(dir, "test", "-tags", "task", "./..."))
	o.Commands = append(o.Commands, runGo(dir, "list", "-f", "gofiles={{ .GoFiles }} ignored={{ .IgnoredGoFiles }}"))
	o.Commands = append(o.Commands, runGo(dir, "list", "-tags", "task", "-f", "gofiles={{ .GoFiles }} ignored={{ .IgnoredGoFiles }}"))
	o.Commands = append(o.Commands, runGo(dir, "test", "Taskfile.go"))

	expectCommand(&o, o.Commands[0], 0, "", "default go test failed although Taskfile is build-tagged")
	expectCommand(&o, o.Commands[1], 0, "", "default go build failed although Taskfile is build-tagged")
	expectCommand(&o, o.Commands[2], 0, "", "go test -tags task failed with a local zuru stub")
	expectCommand(&o, o.Commands[3], 0, "ignored=[Taskfile.go]", "default go list did not classify Taskfile.go as ignored")
	expectCommand(&o, o.Commands[4], 0, "gofiles=[Taskfile.go", "go list -tags task did not include Taskfile.go")
	expectCommand(&o, o.Commands[5], 0, "", "named-file go test Taskfile.go failed")
	return o
}

func scenarioMissingZuruDependency() outcome {
	dir := writeFixture(true, false)
	o := outcome{Scenario: "missing-zuru-dependency", OK: true}
	def := runGo(dir, "test", "./...")
	tagged := runGo(dir, "test", "-tags", "task", "./...")
	o.Commands = append(o.Commands, def, tagged)
	expectCommand(&o, def, 0, "", "default go test did not ignore a task file with a missing zuru dependency")
	expectCommand(&o, tagged, 1, "no required module provides package github.com/podhmo/zuru/task", "-tags task did not expose the missing zuru dependency")
	return o
}

func scenarioDuplicateSymbol() outcome {
	dir := writeFixture(false, true)
	o := outcome{Scenario: "duplicate-symbol-with-app", OK: true}
	def := runGo(dir, "test", "./...")
	tagged := runGo(dir, "test", "-tags", "task", "./...")
	o.Commands = append(o.Commands, def, tagged)
	expectCommand(&o, def, 0, "", "default go test did not hide the duplicate task helper")
	expectCommand(&o, tagged, 1, "Duplicate redeclared", "-tags task did not expose the duplicate symbol collision")
	return o
}

func scenarioModuleLess() outcome {
	dir, err := os.MkdirTemp("", "zuru-taskfile-tooling-moduleless-")
	must(err)
	must(os.WriteFile(filepath.Join(dir, "Taskfile.go"), []byte(taskfileSource(false)), 0644))
	o := outcome{Scenario: "module-less-directory", OK: true}
	test := runGo(dir, "test", "./...")
	list := runGo(dir, "list", "-f", "gofiles={{ .GoFiles }} ignored={{ .IgnoredGoFiles }}")
	o.Commands = append(o.Commands, test, list)
	expectCommand(&o, test, 1, "does not contain main module", "module-less go test did not fail as expected")
	expectCommand(&o, list, 1, "go.mod file not found", "module-less go list did not fail as expected")
	return o
}

func scenarioGoplsBuildTags() outcome {
	dir := writeFixture(false, false)
	taskfile := filepath.Join(dir, "Taskfile.go")
	b, err := os.ReadFile(taskfile)
	must(err)
	must(os.WriteFile(taskfile, append(b, []byte("\nfunc Broken() { undefinedSymbol() }\n")...), 0644))

	o := outcome{Scenario: "gopls-build-tags", OK: true}
	gopls, err := exec.LookPath("gopls")
	if err != nil {
		o.Unexpected = "gopls is not installed; install golang.org/x/tools/gopls@v0.25.0"
		return o
	}
	def := runCommand(dir, nil, gopls, "check", "Taskfile.go")
	tagged := runCommand(dir, []string{"GOFLAGS=-tags=task"}, gopls, "check", "Taskfile.go")
	o.Commands = append(o.Commands, def, tagged)
	if strings.Contains(def.Output, "undefinedSymbol") {
		o.Unexpected = "gopls default unexpectedly type-checked the build-tagged Taskfile"
	}
	if !strings.Contains(tagged.Output, "undefined: undefinedSymbol") {
		o.Unexpected = "gopls with GOFLAGS=-tags=task did not report the type error: " + tagged.Output
	}
	return o
}

func writeFixture(missingDep, duplicate bool) string {
	dir, err := os.MkdirTemp("", "zuru-taskfile-tooling-")
	must(err)
	app := `package main

func main() {}
`
	if duplicate {
		app += "\nfunc Duplicate() {}\n"
	}
	must(os.WriteFile(filepath.Join(dir, "app.go"), []byte(app), 0644))
	must(os.WriteFile(filepath.Join(dir, "Taskfile.go"), []byte(taskfileSource(duplicate)), 0644))
	gomod := "module fixture\n\ngo 1.27.0\n"
	if !missingDep {
		gomod += "\nrequire github.com/podhmo/zuru v0.0.0\n\nreplace github.com/podhmo/zuru => ./zurustub\n"
		writeZuruStub(dir)
	}
	must(os.WriteFile(filepath.Join(dir, "go.mod"), []byte(gomod), 0644))
	return dir
}

func taskfileSource(duplicate bool) string {
	src := `//go:build task

package main

import "github.com/podhmo/zuru/task"

// Build runs the build.
func Build() error { return task.Run("go", "version") }
`
	if duplicate {
		src += "\nfunc Duplicate() {}\n"
	}
	return src
}

func writeZuruStub(root string) {
	mod := "module github.com/podhmo/zuru\n\ngo 1.27.0\n"
	must(os.MkdirAll(filepath.Join(root, "zurustub", "task"), 0755))
	must(os.WriteFile(filepath.Join(root, "zurustub", "go.mod"), []byte(mod), 0644))
	stub := `package task

func Run(name string, args ...string) error { panic("minigo intrinsic") }
`
	must(os.WriteFile(filepath.Join(root, "zurustub", "task", "task.go"), []byte(stub), 0644))
}

func runGo(dir string, args ...string) commandResult {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = dir
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			code = -1
		}
	}
	return commandResult{Command: "go " + strings.Join(args, " "), Code: code, Output: cleanOutput(out.String(), dir)}
}

func runCommand(dir string, extraEnv []string, name string, args ...string) commandResult {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), extraEnv...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			code = -1
		}
	}
	return commandResult{Command: name + " " + strings.Join(args, " "), Code: code, Output: cleanOutput(out.String(), dir)}
}

func expectCommand(o *outcome, r commandResult, code int, contains, message string) {
	ok := r.Code == code && (contains == "" || strings.Contains(r.Output, contains))
	if !ok && o.Unexpected == "" {
		o.Unexpected = fmt.Sprintf("%s: command %q code=%d output=%q", message, r.Command, r.Code, r.Output)
	}
}

func cleanOutput(s, dir string) string {
	return strings.ReplaceAll(strings.TrimSpace(s), dir, "$DIR")
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}
