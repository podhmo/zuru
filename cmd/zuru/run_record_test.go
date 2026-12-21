package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunStoresFullEventStream(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

// Default produces a small event stream.
func Default() error {
    task.Log("stored")
    return task.Run("sh", "-c", "printf 'command-out\\n'")
}
`,
	})
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("exit code = %d: %#v", code, events)
	}
	end := eventsOfType(events, "run.end")[0]
	if _, ok := end.Data["failure_digest"]; ok {
		t.Fatalf("successful run should omit failure_digest: %#v", end.Data)
	}
	recordPath, ok := end.Data["run_record_path"].(string)
	if !ok || recordPath == "" {
		t.Fatalf("run.end lacks run_record_path: %#v", end.Data)
	}
	wantPath := filepath.Join(dir, ".zuru", "runs", events[0].RunID+".jsonl")
	if recordPath != wantPath {
		t.Fatalf("run_record_path = %q, want %q", recordPath, wantPath)
	}
	info, err := os.Stat(recordPath)
	if err != nil {
		t.Fatalf("run record is not statable: %v", err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("run record mode = %o, want 600", info.Mode().Perm())
	}
	contents, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatalf("run record is not readable: %v", err)
	}
	stored := decodeEvents(t, contents)
	if len(stored) != len(events) {
		t.Fatalf("stored event count = %d, stdout event count = %d", len(stored), len(events))
	}
	for i := range events {
		if stored[i].Type != events[i].Type || stored[i].Seq != events[i].Seq || stored[i].RunID != events[i].RunID {
			t.Fatalf("stored event %d mismatch: stored=%#v stdout=%#v", i, stored[i], events[i])
		}
	}
	if len(eventsOfType(stored, "log")) != 1 || len(eventsOfType(stored, "cmd.stdout")) != 1 {
		t.Fatalf("run record lacks task log or command output: %#v", stored)
	}
	gitignore, err := os.ReadFile(filepath.Join(dir, ".zuru", "runs", ".gitignore"))
	if err != nil {
		t.Fatalf("run record .gitignore is not readable: %v", err)
	}
	if string(gitignore) != "*\n" {
		t.Fatalf("run record .gitignore = %q", gitignore)
	}
}

func TestQuietRunRecordKeepsSuppressedEvents(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import (
    "fmt"
    "github.com/podhmo/zuru/task"
)

// Default produces routine output.
func Default() error {
    fmt.Println("script-out")
    task.Log("script-log")
    return task.Run("sh", "-c", "printf 'command-out\\n'")
}
`,
	})
	var buf bytes.Buffer
	code := runMain(context.Background(), []string{"run", "--quiet", "-f", filepath.Join(dir, "Taskfile.go")}, &buf)
	if code != 0 {
		t.Fatalf("exit code = %d, output=%q", code, buf.String())
	}
	if buf.Len() != 0 {
		t.Fatalf("quiet successful run wrote output: %q", buf.String())
	}
	paths, err := filepath.Glob(filepath.Join(dir, ".zuru", "runs", "*.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 1 {
		t.Fatalf("run record count = %d, want 1: %#v", len(paths), paths)
	}
	contents, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	stored := decodeEvents(t, contents)
	for _, typ := range []string{"run.start", "script.output", "log", "cmd.stdout", "run.end"} {
		if len(eventsOfType(stored, typ)) == 0 {
			t.Fatalf("run record lacks %s events: %#v", typ, stored)
		}
	}
	end := eventsOfType(stored, "run.end")[0]
	if end.Data["run_record_path"] != paths[0] {
		t.Fatalf("stored run.end run_record_path = %#v, want %q", end.Data["run_record_path"], paths[0])
	}
}

func TestRunRecordWriteFailureIsReported(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

// Default succeeds.
func Default() {}
`,
	})
	recordPath := filepath.Join(t.TempDir(), "broken-run-record.jsonl")
	old := createRunRecord
	createRunRecord = func(_, _ string) (eventLogFile, error) {
		return &failingEventLog{name: recordPath}, nil
	}
	t.Cleanup(func() { createRunRecord = old })

	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 3 {
		t.Fatalf("exit code = %d, want 3: %#v", code, events)
	}
	errors := eventsOfType(events, "error")
	if len(errors) != 1 {
		t.Fatalf("error event count = %d, want 1: %#v", len(errors), events)
	}
	errObj := errors[0].Data["error"].(map[string]any)
	if errObj["kind"] != "internal" || errObj["operation"] != "write run record" {
		t.Fatalf("run record write error mismatch: %#v", errObj)
	}
	end := eventsOfType(events, "run.end")[0]
	if end.Data["status"] != "error" || end.Data["exit_code"] != float64(3) || end.Data["run_record_incomplete"] != true || end.Data["run_record_path"] != recordPath {
		t.Fatalf("run record failure run.end mismatch: %#v", end.Data)
	}
}

func TestRunRecordFinalWriteFailureUpdatesTerminalEvent(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

// Default succeeds.
func Default() {}
`,
	})
	recordPath := filepath.Join(t.TempDir(), "final-write-failure.jsonl")
	old := createRunRecord
	createRunRecord = func(_, _ string) (eventLogFile, error) {
		return &failOnRunEndEventLog{name: recordPath}, nil
	}
	t.Cleanup(func() { createRunRecord = old })

	code, events := runCLI(t, "run", "--quiet", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 3 {
		t.Fatalf("exit code = %d, want 3: %#v", code, events)
	}
	if len(events) != 1 || events[0].Type != "run.end" {
		t.Fatalf("final write failure event types mismatch: %#v", events)
	}
	end := events[0].Data
	if end["status"] != "error" || end["exit_code"] != float64(3) || end["run_record_incomplete"] != true || end["run_record_path"] != recordPath {
		t.Fatalf("final write failure run.end mismatch: %#v", end)
	}
}

func TestQuietRunRecordKeepsFailureDiagnostics(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import (
    "errors"
    "fmt"
)

// Fail produces output before failing.
func Fail() error {
    fmt.Println("before-failure")
    return errors.New("boom")
}
`,
	})
	code, events := runCLI(t, "run", "-q", "-f", filepath.Join(dir, "Taskfile.go"), "Fail")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if len(events) != 2 || events[0].Type != "error" || events[1].Type != "run.end" {
		t.Fatalf("quiet failure event types mismatch: %#v", events)
	}
	errObj := events[0].Data["error"].(map[string]any)
	if errObj["kind"] != "task" || !strings.Contains(errObj["message"].(string), "boom") {
		t.Fatalf("quiet failure error mismatch: %#v", errObj)
	}
	if events[1].Data["status"] != "error" || events[1].Data["exit_code"] != float64(1) {
		t.Fatalf("quiet run.end mismatch: %#v", events[1])
	}
	recordPath, ok := events[1].Data["run_record_path"].(string)
	if !ok || recordPath == "" {
		t.Fatalf("quiet run.end lacks run_record_path: %#v", events[1].Data)
	}
	contents, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatalf("run record is not readable: %v", err)
	}
	logEvents := decodeEvents(t, contents)
	if len(eventsOfType(logEvents, "run.start")) != 1 || len(eventsOfType(logEvents, "task.start")) != 1 {
		t.Fatalf("run record lacks lifecycle events: %#v", logEvents)
	}
	outputs := eventsOfType(logEvents, "script.output")
	if len(outputs) != 1 || outputs[0].Data["text"] != "before-failure\n" {
		t.Fatalf("run record lacks suppressed script output: %#v", outputs)
	}
}

func TestQuietRunRecordCreateFailureStaysQuiet(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

// Default succeeds.
func Default() {}
`,
	})
	old := createRunRecord
	createRunRecord = func(_, _ string) (eventLogFile, error) {
		return nil, errors.New("run record unavailable")
	}
	t.Cleanup(func() { createRunRecord = old })

	code, events := runCLI(t, "run", "--quiet", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 3 {
		t.Fatalf("exit code = %d, want 3: %#v", code, events)
	}
	if len(events) != 2 || events[0].Type != "error" || events[1].Type != "run.end" {
		t.Fatalf("quiet create failure event types mismatch: %#v", events)
	}
	errObj := events[0].Data["error"].(map[string]any)
	if errObj["kind"] != "internal" || errObj["operation"] != "create run record" {
		t.Fatalf("run record create error mismatch: %#v", errObj)
	}
	if events[1].Data["run_record_path"] != nil {
		t.Fatalf("quiet create failure unexpectedly has run_record_path: %#v", events[1].Data)
	}
}

func TestQuietTextRunKeepsFullRunRecord(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "errors"

// Fail fails.
func Fail() error { return errors.New("boom") }
`,
	})
	code, output := runCLIOutput(t, "run", "--quiet", "--format=text", "-f", filepath.Join(dir, "Taskfile.go"), "Fail")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1; output=%q", code, output)
	}
	if strings.Contains(output, `"type"`) || !strings.Contains(output, "error[task]: boom") {
		t.Fatalf("quiet text output mismatch:\n%s", output)
	}
	recordPath := runRecordPathFromTextOutput(t, output)
	contents, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatalf("run record is not readable: %v", err)
	}
	logEvents := decodeEvents(t, contents)
	if len(eventsOfType(logEvents, "run.start")) != 1 || len(eventsOfType(logEvents, "task.start")) != 1 {
		t.Fatalf("run record is not the full JSONL stream: %#v", logEvents)
	}
}

func TestTextRunKeepsFullRunRecordOnFailure(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import (
    "errors"
    "fmt"
)

// Fail emits output then fails.
func Fail() error {
    fmt.Println("before-failure")
    return errors.New("boom")
}
`,
	})
	code, output := runCLIOutput(t, "run", "--format=text", "-f", filepath.Join(dir, "Taskfile.go"), "Fail")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1; output=%q", code, output)
	}
	if strings.Contains(output, `"type"`) || !strings.Contains(output, "before-failure") || !strings.Contains(output, "error[task]: boom") {
		t.Fatalf("text output mismatch:\n%s", output)
	}
	recordPath := runRecordPathFromTextOutput(t, output)
	contents, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatalf("run record is not readable: %v", err)
	}
	logEvents := decodeEvents(t, contents)
	for typ, want := range map[string]int{"run.start": 1, "load.entry": 1, "task.start": 1, "script.output": 1, "error": 1, "run.end": 1} {
		if got := len(eventsOfType(logEvents, typ)); got != want {
			t.Fatalf("run record %s count = %d, want %d: %#v", typ, got, want, logEvents)
		}
	}
}

func TestTextRunKeepsRunRecordOnSuccess(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "fmt"

// OK succeeds.
func OK() error {
    fmt.Println("ok-output")
    return nil
}
`,
	})
	code, output := runCLIOutput(t, "run", "--format=text", "-f", filepath.Join(dir, "Taskfile.go"), "OK")
	if code != 0 {
		t.Fatalf("exit code = %d, output=%q", code, output)
	}
	if !strings.Contains(output, "ok-output") {
		t.Fatalf("text output mismatch:\n%s", output)
	}
	paths, err := filepath.Glob(filepath.Join(dir, ".zuru", "runs", "*.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 1 {
		t.Fatalf("run record count = %d, want 1: %#v", len(paths), paths)
	}
	contents, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	stored := decodeEvents(t, contents)
	outputs := eventsOfType(stored, "script.output")
	if len(outputs) != 1 || outputs[0].Data["text"] != "ok-output\n" {
		t.Fatalf("successful text run record lacks script output: %#v", outputs)
	}
}

func TestTextUsageErrorHasNoRunRecord(t *testing.T) {
	code, output := runCLIOutput(t, "run", "--format=text", "--unknown")
	if code != 2 {
		t.Fatalf("exit code = %d, want 2; output=%q", code, output)
	}
	if !strings.Contains(output, "error[usage]:") {
		t.Fatalf("text usage output lacks error:\n%s", output)
	}
	if strings.Contains(output, "run record:") {
		t.Fatalf("text usage output unexpectedly has run record path:\n%s", output)
	}
}
