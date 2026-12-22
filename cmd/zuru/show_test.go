package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestShowOutputsStoredRun(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

// Default logs one line.
func Default() { task.Log("stored") }
`,
	})
	code, runEvents := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("run exit code = %d", code)
	}
	code, shown := runCLI(t, "show", "-f", filepath.Join(dir, "Taskfile.go"), "last")
	if code != 0 {
		t.Fatalf("show exit code = %d: %#v", code, shown)
	}
	if len(shown) != len(runEvents) {
		t.Fatalf("shown event count = %d, run event count = %d", len(shown), len(runEvents))
	}
	for i := range runEvents {
		if shown[i].Type != runEvents[i].Type || shown[i].Seq != runEvents[i].Seq || shown[i].RunID != runEvents[i].RunID {
			t.Fatalf("shown event %d mismatch: shown=%#v run=%#v", i, shown[i], runEvents[i])
		}
	}
}

func TestShowFailedSelectsFailureSpans(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

// Fail fails after writing stderr.
func Fail() error { return task.Run("sh", "-c", "printf 'err1\\nerr2\\n' >&2; exit 7") }
`,
	})
	code, _ := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "Fail")
	if code != 1 {
		t.Fatalf("run exit code = %d, want 1", code)
	}
	code, shown := runCLI(t, "show", "-f", filepath.Join(dir, "Taskfile.go"), "last", "--failed")
	if code != 0 {
		t.Fatalf("show exit code = %d: %#v", code, shown)
	}
	if len(eventsOfType(shown, "task.start")) != 1 || len(eventsOfType(shown, "task.end")) != 1 || len(eventsOfType(shown, "cmd.end")) != 1 {
		t.Fatalf("failed show lifecycle mismatch: %#v", shown)
	}
	stderr := eventsOfType(shown, "cmd.stderr")
	if len(stderr) != 2 || stderr[0].Data["text"] != "err1" || stderr[1].Data["text"] != "err2" {
		t.Fatalf("failed show stderr mismatch: %#v", stderr)
	}
	if len(eventsOfType(shown, "run.start")) != 0 || len(eventsOfType(shown, "run.end")) != 0 || len(eventsOfType(shown, "error")) != 0 {
		t.Fatalf("failed show should contain only failure spans and related output: %#v", shown)
	}
}

func TestShowFailedUsesStoredFailuresWhenDigestOmitsEntries(t *testing.T) {
	const failureCount = 48
	var taskfile strings.Builder
	taskfile.WriteString(`//go:build task

package main

import "github.com/podhmo/zuru/task"

// Default runs many failing dependencies.
func Default() error {
	task.Deps(
`)
	for i := 0; i < failureCount; i++ {
		fmt.Fprintf(&taskfile, "\t\tFail%02d,\n", i)
	}
	taskfile.WriteString("\t)\n\treturn nil\n}\n")
	for i := 0; i < failureCount; i++ {
		fmt.Fprintf(&taskfile, `
// Fail%02d fails after writing stderr.
func Fail%02d() error { return task.Sh("printf 'failure %02d detail\\n' >&2; exit 7") }
`, i, i, i)
	}
	dir := writeFixture(t, map[string]string{"Taskfile.go": taskfile.String()})
	code, runEvents := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 1 {
		t.Fatalf("run exit code = %d, want 1", code)
	}
	runEnd := eventsOfType(runEvents, "run.end")[0]
	omitted, _ := runEnd.Data["failure_digest_omitted"].(float64)
	if omitted == 0 {
		t.Fatalf("test fixture did not omit digest entries: %#v", runEnd.Data)
	}

	code, shown := runCLI(t, "show", "-f", filepath.Join(dir, "Taskfile.go"), "last", "--failed")
	if code != 0 {
		t.Fatalf("show exit code = %d: %#v", code, shown)
	}
	stderr := eventsOfType(shown, "cmd.stderr")
	if len(stderr) != failureCount {
		t.Fatalf("failed show stderr count = %d, want %d: %#v", len(stderr), failureCount, stderr)
	}
}

func TestShowTaskFiltersSelectedTask(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

// A logs A.
func A() { task.Log("a") }

// B logs B.
func B() { task.Log("b") }
`,
	})
	code, runEvents := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "A", "B")
	if code != 0 {
		t.Fatalf("run exit code = %d", code)
	}
	runID := runEvents[0].RunID
	code, shown := runCLI(t, "show", "-f", filepath.Join(dir, "Taskfile.go"), runID, "--task", "A")
	if code != 0 {
		t.Fatalf("show exit code = %d: %#v", code, shown)
	}
	logs := eventsOfType(shown, "log")
	if len(logs) != 1 || logs[0].Data["message"] != "a" {
		t.Fatalf("task-filtered logs mismatch: %#v", logs)
	}
	for _, ev := range shown {
		if ev.Task != "" && ev.Task != "A" {
			t.Fatalf("task-filtered output contains unrelated task event: %#v", ev)
		}
	}
}

func TestShowUsageErrorDoesNotStartRunEnvelope(t *testing.T) {
	for _, args := range [][]string{
		{"show", "--task"},
		{"show", "--format", "yaml"},
		{"--format", "yaml", "show"},
	} {
		code, events := runCLI(t, args...)
		if code != 2 {
			t.Fatalf("show usage exit code = %d, want 2, args=%v", code, args)
		}
		if len(events) != 1 || events[0].Type != "error" || events[0].Data["error"].(map[string]any)["kind"] != "usage" {
			t.Fatalf("show usage error mismatch for %v: %#v", args, events)
		}
	}
}

func TestShowFailedOnSuccessfulRunOutputsNothing(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

// Default succeeds.
func Default() {}
`,
	})
	code, _ := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("run exit code = %d", code)
	}
	code, output := runCLIOutput(t, "show", "-f", filepath.Join(dir, "Taskfile.go"), "last", "--failed")
	if code != 0 {
		t.Fatalf("show exit code = %d, output=%q", code, output)
	}
	if output != "" {
		t.Fatalf("failed show on successful run wrote output: %q", output)
	}
}
