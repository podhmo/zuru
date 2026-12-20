package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type result struct {
	Scenario string `json:"scenario"`
	ExitCode int    `json:"exit_code"`
	Passed   bool   `json:"passed"`
	Detail   string `json:"detail,omitempty"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	repo, err := filepath.Abs("../..")
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "zuru-taskfile-test-layout-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	bin := filepath.Join(tmp, "zuru")
	build := exec.Command("go", "build", "-o", bin, "./cmd/zuru")
	build.Dir = repo
	if out, err := build.CombinedOutput(); err != nil {
		return fmt.Errorf("build zuru: %w\n%s", err, out)
	}

	fixture := filepath.Join(tmp, "fixture")
	if err := os.MkdirAll(filepath.Join(fixture, "testdata", "zuru"), 0755); err != nil {
		return err
	}
	gomod := "module fixture.test/layout\n\ngo 1.27.0\n\nrequire github.com/podhmo/zuru v0.0.0\n\nreplace github.com/podhmo/zuru => " + repo + "\n"
	files := map[string]string{
		"go.mod": gomod,
		"app.go": `package main

func appValue() string { return "app" }
`,
		"Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

func renderName(name string) string {
    if name == "" { return "default" }
    return "task-" + name
}

// Default uses a command result.
func Default() error {
    out, err := task.Output("printf", "replay-me")
    if err != nil { return err }
    task.Log("got", out)
    return nil
}
`,
		"taskfile_test.go": `//go:build task

package main

import "testing"

func TestRenderName(t *testing.T) {
    if got := renderName("api"); got != "task-api" { t.Fatalf("got %q", got) }
    if got := renderName(""); got != "default" { t.Fatalf("got %q", got) }
}
`,
	}
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(fixture, name), []byte(src), 0644); err != nil {
			return err
		}
	}

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	emit := func(res result) error { return enc.Encode(res) }

	code, out := runGoTest(fixture, false)
	if err := emit(result{Scenario: "go-test-default", ExitCode: code, Passed: code == 0 && !strings.Contains(out, "TestRenderName"), Detail: summarizeTestOutput(out)}); err != nil {
		return err
	}
	code, out = runGoTest(fixture, true)
	if err := emit(result{Scenario: "go-test-tags-task", ExitCode: code, Passed: code == 0 && strings.Contains(out, "TestRenderName"), Detail: summarizeTestOutput(out)}); err != nil {
		return err
	}

	badTest := `//go:build task

package main

import (
    "testing"
    "github.com/podhmo/zuru/task"
)

func TestDirectIntrinsic(t *testing.T) {
    _, _ = task.Output("printf", "x")
}
`
	badPath := filepath.Join(fixture, "intrinsic_test.go")
	if err := os.WriteFile(badPath, []byte(badTest), 0644); err != nil {
		return err
	}
	code, out = runGoTest(fixture, true)
	passed := code != 0 && strings.Contains(out, "minigo intrinsic")
	if err := emit(result{Scenario: "go-test-direct-intrinsic", ExitCode: code, Passed: passed, Detail: summarizeTestOutput(out)}); err != nil {
		return err
	}
	if err := os.Remove(badPath); err != nil {
		return err
	}

	trace := filepath.Join(fixture, "testdata", "zuru", "default.trace.jsonl")
	code, out = runZuru(bin, fixture, "run", "-f", filepath.Join(fixture, "Taskfile.go"), "--record-commands", trace)
	if err := emit(result{Scenario: "zuru-record-to-testdata", ExitCode: code, Passed: code == 0, Detail: compact(out)}); err != nil {
		return err
	}
	code, out = runZuru(bin, fixture, "run", "-f", filepath.Join(fixture, "Taskfile.go"), "--replay-commands", trace)
	replayed := code == 0 && strings.Contains(out, "replay-me")
	if err := emit(result{Scenario: "zuru-replay-from-testdata", ExitCode: code, Passed: replayed, Detail: compact(out)}); err != nil {
		return err
	}
	return nil
}

func runGoTest(dir string, tags bool) (int, string) {
	args := []string{"test", "-v"}
	if tags {
		args = append(args, "-tags", "task")
	}
	args = append(args, "./...")
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	return exitCode(err), out.String()
}

func runZuru(bin, dir string, args ...string) (int, string) {
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	return exitCode(err), out.String()
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	if exit, ok := err.(*exec.ExitError); ok {
		return exit.ExitCode()
	}
	return -1
}

func summarizeTestOutput(s string) string {
	var lines []string
	for _, line := range strings.Split(s, "\n") {
		if strings.Contains(line, "TestRenderName") || strings.Contains(line, "TestDirectIntrinsic") || strings.Contains(line, "minigo intrinsic") || strings.HasPrefix(line, "ok") || strings.HasPrefix(line, "FAIL") || strings.Contains(line, "[no test files]") {
			lines = append(lines, line)
		}
	}
	return compact(strings.Join(lines, "\n"))
}

func compact(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 500 {
		return s[:500] + "..."
	}
	return s
}
