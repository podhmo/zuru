package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestRerunFailedRestoresCanonicalTaskArgs(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import (
    "errors"
    "fmt"
    "strings"
    "github.com/podhmo/zuru/task"
)

// Deploy deploys with typed args.
func Deploy(env string, retries int, dryRun bool, tags []string) error {
    task.Log("tags", strings.Join(tags, "|"))
    want := []string{"alpha", "", "space value", "日本語"}
    if len(tags) != len(want) {
        return fmt.Errorf("tags length = %d, want %d", len(tags), len(want))
    }
    for i := range want {
        if tags[i] != want[i] {
            return fmt.Errorf("tags[%d] = %q, want %q", i, tags[i], want[i])
        }
    }
    if task.Env("ZURU_TEST_FAIL") == "1" {
        return errors.New("boom")
    }
    return nil
}
`,
	})
	taskfile := filepath.Join(dir, "Taskfile.go")
	input := `{"name":"Deploy","args":["prod",2,true,["alpha","","space value","日本語"]]}`
	wantArgs := []any{"prod", float64(2), true, []any{"alpha", "", "space value", "日本語"}}
	wantLog := "tags alpha||space value|日本語"

	t.Setenv("ZURU_TEST_FAIL", "1")
	code, initialEvents := runCLI(t, "run", "-f", taskfile, "--task-json", input)
	if code != 1 {
		t.Fatalf("initial exit code = %d, want 1", code)
	}
	initialStarts := eventsOfType(initialEvents, "task.start")
	if len(initialStarts) != 1 || !reflect.DeepEqual(initialStarts[0].Data["args"], wantArgs) {
		t.Fatalf("initial args = %#v, want %#v", initialStarts[0].Data["args"], wantArgs)
	}
	initialLogs := eventsOfType(initialEvents, "log")
	if len(initialLogs) != 1 || initialLogs[0].Data["message"] != wantLog {
		t.Fatalf("initial []string log mismatch: %#v", initialLogs)
	}

	t.Setenv("ZURU_TEST_FAIL", "0")
	code, events := runCLI(t, "run", "-f", taskfile, "--rerun-failed", "last")
	if code != 0 {
		t.Fatalf("rerun exit code = %d: %#v", code, events)
	}
	starts := eventsOfType(events, "task.start")
	if len(starts) != 1 || starts[0].Data["name"] != "Deploy" {
		t.Fatalf("rerun task starts mismatch: %#v", starts)
	}
	if !reflect.DeepEqual(starts[0].Data["args"], wantArgs) {
		t.Fatalf("rerun args = %#v, want %#v", starts[0].Data["args"], wantArgs)
	}
	logs := eventsOfType(events, "log")
	if len(logs) != 1 || logs[0].Data["message"] != wantLog {
		t.Fatalf("rerun []string log mismatch: %#v", logs)
	}
}

func TestRerunFailedPreservesLargeIntegerArgs(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import (
    "errors"
    "fmt"
    "github.com/podhmo/zuru/task"
)

// Check validates a large integer.
func Check(n int) error {
    if task.Env("ZURU_TEST_FAIL") == "1" {
        return errors.New("boom")
    }
    if n != 9007199254740993 {
        return fmt.Errorf("got %d", n)
    }
    return nil
}
`,
	})
	taskfile := filepath.Join(dir, "Taskfile.go")
	t.Setenv("ZURU_TEST_FAIL", "1")
	code, _ := runCLI(t, "run", "-f", taskfile, "Check:9007199254740993")
	if code != 1 {
		t.Fatalf("initial exit code = %d, want 1", code)
	}

	t.Setenv("ZURU_TEST_FAIL", "0")
	code, events := runCLI(t, "run", "-f", taskfile, "--rerun-failed", "last")
	if code != 0 {
		t.Fatalf("rerun exit code = %d: %#v", code, events)
	}
}

func TestRerunFailedSelectsOuterFailedTask(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import (
    "errors"
    "github.com/podhmo/zuru/task"
)

// Setup prepares a mode.
func Setup(mode string) error {
    if mode == "fail" {
        return errors.New("setup failed")
    }
    return nil
}

// Default runs setup.
func Default() error {
    task.Deps(task.F(Setup, task.Env("ZURU_TEST_MODE")))
    return nil
}
`,
	})
	taskfile := filepath.Join(dir, "Taskfile.go")
	t.Setenv("ZURU_TEST_MODE", "fail")
	code, _ := runCLI(t, "run", "-f", taskfile)
	if code != 1 {
		t.Fatalf("initial exit code = %d, want 1", code)
	}

	t.Setenv("ZURU_TEST_MODE", "ok")
	code, events := runCLI(t, "run", "-f", taskfile, "--rerun-failed", "last")
	if code != 0 {
		t.Fatalf("rerun exit code = %d: %#v", code, events)
	}
	var explicit []testEvent
	var dependencyArgs []any
	for _, ev := range eventsOfType(events, "task.start") {
		if ev.Data["origin"] == "explicit" {
			explicit = append(explicit, ev)
		}
		if ev.Data["name"] == "Setup" {
			dependencyArgs = ev.Data["args"].([]any)
		}
	}
	if len(explicit) != 1 || explicit[0].Data["name"] != "Default" {
		t.Fatalf("explicit rerun tasks mismatch: %#v", explicit)
	}
	if !reflect.DeepEqual(dependencyArgs, []any{"ok"}) {
		t.Fatalf("dependency args = %#v, want [ok]", dependencyArgs)
	}
}

func TestRerunFailedUsesRecordedFileSet(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "errors"

// Work is the wrong taskfile's task.
func Work() error { return errors.New("wrong taskfile") }
`,
		"Alt.go": `//go:build task

package main

import (
    "errors"
    "github.com/podhmo/zuru/task"
)

// Work is the recorded task.
func Work() error {
    if task.Env("ZURU_TEST_FAIL") == "1" {
        return errors.New("boom")
    }
    return nil
}
`,
	})
	t.Chdir(dir)
	t.Setenv("ZURU_TEST_FAIL", "1")
	code, _ := runCLI(t, "run", "-f", "Alt.go", "Work")
	if code != 1 {
		t.Fatalf("initial exit code = %d, want 1", code)
	}

	t.Setenv("ZURU_TEST_FAIL", "0")
	code, events := runCLI(t, "run", "--rerun-failed", "last")
	if code != 0 {
		t.Fatalf("rerun exit code = %d: %#v", code, events)
	}
	start := eventsOfType(events, "run.start")[0]
	files := start.Data["files"].([]any)
	if len(files) != 1 || files[0] != filepath.Join(dir, "Alt.go") {
		t.Fatalf("rerun files = %#v, want recorded Alt.go under %s", files, dir)
	}
}

func TestRerunFailedWithoutFailuresRunsNoTasks(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

// Default succeeds.
func Default() {}
`,
	})
	taskfile := filepath.Join(dir, "Taskfile.go")
	code, _ := runCLI(t, "run", "-f", taskfile)
	if code != 0 {
		t.Fatalf("initial exit code = %d", code)
	}
	code, events := runCLI(t, "run", "-f", taskfile, "--rerun-failed", "last")
	if code != 0 {
		t.Fatalf("rerun exit code = %d: %#v", code, events)
	}
	if got := len(eventsOfType(events, "task.start")); got != 0 {
		t.Fatalf("task.start count = %d, want 0: %#v", got, events)
	}
	end := eventsOfType(events, "run.end")[0]
	if end.Data["task_started_count"] != float64(0) {
		t.Fatalf("task_started_count = %#v, want 0", end.Data["task_started_count"])
	}
}

func TestRerunFailedNoopDoesNotTruncateCommandRecording(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

// Default succeeds.
func Default() {}
`,
	})
	taskfile := filepath.Join(dir, "Taskfile.go")
	code, _ := runCLI(t, "run", "-f", taskfile)
	if code != 0 {
		t.Fatalf("initial exit code = %d", code)
	}
	tracePath := filepath.Join(dir, "commands.jsonl")
	if err := os.WriteFile(tracePath, []byte("sentinel\n"), 0644); err != nil {
		t.Fatal(err)
	}
	code, events := runCLI(t, "run", "-f", taskfile, "--rerun-failed", "last", "--record-commands", tracePath)
	if code != 0 {
		t.Fatalf("rerun exit code = %d: %#v", code, events)
	}
	contents, err := os.ReadFile(tracePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(contents) != "sentinel\n" {
		t.Fatalf("command recording = %q, want sentinel", contents)
	}
}

func TestRerunFailedRejectsExplicitTaskSelection(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

// Default succeeds.
func Default() {}
`,
	})
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "--rerun-failed", "last", "Default")
	if code != 2 {
		t.Fatalf("exit code = %d, want 2: %#v", code, events)
	}
	errs := eventsOfType(events, "error")
	if len(errs) != 1 || !strings.Contains(errs[0].Data["error"].(map[string]any)["message"].(string), "--rerun-failed cannot be combined") {
		t.Fatalf("usage error mismatch: %#v", errs)
	}
}

func TestScanRerunFailedTasksRejectsIncompleteRecord(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run.jsonl")
	if err := os.WriteFile(path, []byte("{\"type\":\"run.end\",\"data\":{\"run_record_incomplete\":true}}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := scanRerunFailedTasks(path); err == nil || !strings.Contains(err.Error(), "incomplete") {
		t.Fatalf("scan error = %v, want incomplete record error", err)
	}
}

func TestScanRerunFailedTasksRejectsRecordWithoutRunEnd(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run.jsonl")
	if err := os.WriteFile(path, []byte("{\"type\":\"task.start\",\"span_id\":\"s1\",\"data\":{\"name\":\"Build\",\"args\":[]}}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := scanRerunFailedTasks(path); err == nil || !strings.Contains(err.Error(), "lacks terminal run.end") {
		t.Fatalf("scan error = %v, want missing run.end error", err)
	}
}
