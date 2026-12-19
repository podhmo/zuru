package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/podhmo/minigo"
)

type outcome struct {
	Scenario   string `json:"scenario"`
	Mode       string `json:"mode"`
	Operation  string `json:"operation"`
	OK         bool   `json:"ok"`
	Result     string `json:"result,omitempty"`
	Error      string `json:"error,omitempty"`
	MainInit   bool   `json:"main_init"`
	DepInit    bool   `json:"dep_init"`
	Unexpected string `json:"unexpected,omitempty"`
}

func main() {
	results := []outcome{
		memberScenario("member-default", minigo.GoCompatibleInit),
		memberScenario("member-lazy", minigo.LazyInit),
		callScenario("call-default", minigo.GoCompatibleInit),
		callScenario("call-lazy", minigo.LazyInit),
		callConstantLazyScenario(),
	}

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

func memberScenario(name string, mode minigo.InitMode) outcome {
	dir := writeFixture(name)
	e := newEngine(dir, mode)
	_, err := e.Member(context.Background(), filepath.Join(dir, "Taskfile.go"), "Inspect")
	r := outcome{
		Scenario:  name,
		Mode:      modeName(mode),
		Operation: "Engine.Member(Inspect)",
		OK:        err == nil,
		Error:     errorString(err),
		MainInit:  exists(filepath.Join(dir, "main-init-ran")),
		DepInit:   exists(filepath.Join(dir, "dep-init-ran")),
	}
	expect(&r, r.OK, "member inspection failed: "+r.Error)
	expect(&r, !r.MainInit, "member inspection ran main init")
	expect(&r, !r.DepInit, "member inspection ran dependency init")
	return r
}

func callScenario(name string, mode minigo.InitMode) outcome {
	dir := writeFixture(name)
	e := newEngine(dir, mode)
	v, err := e.RunFiles(context.Background(), []string{filepath.Join(dir, "Taskfile.go")}, "Task")
	r := outcome{
		Scenario:  name,
		Mode:      modeName(mode),
		Operation: "RunFiles(Task)",
		OK:        err == nil,
		Result:    fmt.Sprint(v),
		Error:     errorString(err),
		MainInit:  exists(filepath.Join(dir, "main-init-ran")),
		DepInit:   exists(filepath.Join(dir, "dep-init-ran")),
	}
	if mode == minigo.GoCompatibleInit {
		expect(&r, r.OK, "task call failed: "+r.Error)
		expect(&r, r.MainInit, "GoCompatibleInit call did not run main init")
		expect(&r, r.DepInit, "GoCompatibleInit call did not run dependency init")
		expect(&r, r.Result == "main-init:dep-init", "GoCompatibleInit result mismatch: "+r.Result)
	} else {
		expect(&r, !r.OK, "LazyInit call unexpectedly succeeded with uninitialized package state: "+r.Result)
		expect(&r, strings.Contains(r.Error, "unsupported types"), "LazyInit call did not expose uninitialized state in the result error: "+r.Error)
		expect(&r, !r.MainInit, "LazyInit call ran main init")
		expect(&r, !r.DepInit, "LazyInit call ran dependency init")
	}
	return r
}

func callConstantLazyScenario() outcome {
	dir := writeFixture("call-lazy-constant")
	e := newEngine(dir, minigo.LazyInit)
	v, err := e.RunFiles(context.Background(), []string{filepath.Join(dir, "Taskfile.go")}, "Constant")
	r := outcome{
		Scenario:  "call-lazy-constant",
		Mode:      modeName(minigo.LazyInit),
		Operation: "RunFiles(Constant)",
		OK:        err == nil,
		Result:    fmt.Sprint(v),
		Error:     errorString(err),
		MainInit:  exists(filepath.Join(dir, "main-init-ran")),
		DepInit:   exists(filepath.Join(dir, "dep-init-ran")),
	}
	expect(&r, r.OK, "constant task call failed: "+r.Error)
	expect(&r, r.Result == "ok", "constant task result mismatch: "+r.Result)
	expect(&r, !r.MainInit, "LazyInit constant call ran main init")
	expect(&r, !r.DepInit, "LazyInit constant call ran dependency init")
	return r
}

func writeFixture(slug string) string {
	dir, err := os.MkdirTemp("", "zuru-init-mode-"+slug+"-")
	must(err)
	files := map[string]string{
		"go.mod": "module fixture.test/initmode\n\ngo 1.27.0\n",
		"Taskfile.go": `//go:build task

package main

import (
	"os"
	"fixture.test/initmode/dep"
)

var state string

func init() {
	state = "main-init"
	_ = os.WriteFile("main-init-ran", []byte("yes\n"), 0644)
}

func Inspect(x dep.T) {}

func Task() string { return state + ":" + dep.F() }

func Constant() string { return "ok" }
`,
		"dep/dep.go": `package dep

import "os"

var state string

func init() {
	state = "dep-init"
	_ = os.WriteFile("dep-init-ran", []byte("yes\n"), 0644)
}

type T struct{}

func F() string { return state }
`,
	}
	for name, src := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		must(os.MkdirAll(filepath.Dir(path), 0755))
		must(os.WriteFile(path, []byte(src), 0644))
	}
	return dir
}

func newEngine(dir string, mode minigo.InitMode) *minigo.Engine {
	return minigo.NewEngine(dir,
		minigo.WithWorkingDir(dir),
		minigo.WithOutput(io.Discard),
		minigo.WithInitMode(mode),
	)
}

func modeName(mode minigo.InitMode) string {
	if mode == minigo.LazyInit {
		return "LazyInit"
	}
	return "GoCompatibleInit"
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func expect(r *outcome, ok bool, message string) {
	if !ok && r.Unexpected == "" {
		r.Unexpected = message
	}
}

func errorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}
