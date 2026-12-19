package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type testEvent struct {
	Type  string         `json:"type"`
	Task  string         `json:"task"`
	Data  map[string]any `json:"data"`
	Seq   int            `json:"seq"`
	RunID string         `json:"run_id"`
}

func decodeEvents(t *testing.T, b []byte) []testEvent {
	t.Helper()
	var out []testEvent
	for _, line := range bytes.Split(bytes.TrimSpace(b), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var ev testEvent
		if err := json.Unmarshal(line, &ev); err != nil {
			t.Fatalf("output line is not JSONL: %q: %v", line, err)
		}
		if ev.Type == "" || ev.Seq == 0 || ev.RunID == "" {
			t.Fatalf("event lacks common fields: %s", line)
		}
		out = append(out, ev)
	}
	return out
}

func eventsOfType(events []testEvent, typ string) []testEvent {
	var out []testEvent
	for _, ev := range events {
		if ev.Type == typ {
			out = append(out, ev)
		}
	}
	return out
}

func writeFixture(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	files["go.mod"] = "module fixture.test/zuru-cli\n\ngo 1.27.0\n"
	for name, src := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func runCLI(t *testing.T, args ...string) (int, []testEvent) {
	t.Helper()
	var buf bytes.Buffer
	code := runMain(context.Background(), args, &buf)
	return code, decodeEvents(t, buf.Bytes())
}

func TestListUsesExplicitFileSet(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

// Build builds it.
func Build() error { return nil }

func helper() {}
`,
		"task_helpers.go": `//go:build task

package main

// Deploy deploys somewhere.
func Deploy(env string) {}
`,
		"unrelated.go": `package main

// Serve is application code, not a task in the explicit file set.
func Serve() {}
`,
	})
	code, events := runCLI(t, "list", "-f", filepath.Join(dir, "Taskfile.go"), "-f", filepath.Join(dir, "task_helpers.go"))
	if code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	infos := eventsOfType(events, "task.info")
	if len(infos) != 2 {
		t.Fatalf("task.info count = %d, want 2: %#v", len(infos), infos)
	}
	got := infos[0].Data["name"].(string) + "," + infos[1].Data["name"].(string)
	if got != "Build,Deploy" {
		t.Fatalf("tasks = %s", got)
	}
	if eventsOfType(events, "run.start")[0].Data["cwd"] != dir {
		t.Fatalf("run.start cwd = %#v, want %s", eventsOfType(events, "run.start")[0].Data["cwd"], dir)
	}
}

func TestRunSharesSessionAcrossTopLevelTasksAndTracesSourceImport(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"subpkg/sub.go": `package subpkg
func Value() string { return "sub" }
`,
		"Taskfile.go": `//go:build task

package main

import (
    "fmt"
    "fixture.test/zuru-cli/subpkg"
    "github.com/podhmo/zuru/task"
)

var n int

// Bump increments state.
func Bump() { n++; task.Log("n", n) }

// Read reads state.
func Read() { task.Log("n", n); fmt.Println(subpkg.Value()) }
`,
	})
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "Bump", "Read")
	if code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	logs := eventsOfType(events, "log")
	if len(logs) != 2 || logs[0].Data["message"] != "n 1" || logs[1].Data["message"] != "n 1" {
		t.Fatalf("shared-state logs mismatch: %#v", logs)
	}
	if len(eventsOfType(events, "load.package")) == 0 {
		t.Fatalf("load.package event missing: %#v", events)
	}
	outputs := eventsOfType(events, "script.output")
	if len(outputs) == 0 || outputs[0].Data["text"] != "sub\n" {
		t.Fatalf("script.output mismatch: %#v", outputs)
	}
	end := eventsOfType(events, "run.end")[0]
	if end.Data["task_count"] != float64(2) {
		t.Fatalf("task_count = %#v", end.Data["task_count"])
	}
}

func TestRunTaskJSONArgs(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

// Deploy deploys somewhere.
func Deploy(env, region string) { task.Log(env, region) }
`,
	})
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "--task-json", `{"name":"Deploy","args":["prod,eu","west 1"]}`)
	if code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	logs := eventsOfType(events, "log")
	if len(logs) != 1 || logs[0].Data["message"] != "prod,eu west 1" {
		t.Fatalf("task-json args mismatch: %#v", logs)
	}
}

func TestTaskErrorProducesStructuredError(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "errors"

// Fail returns an error.
func Fail() error { return errors.New("boom") }
`,
	})
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "Fail")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	ends := eventsOfType(events, "task.end")
	if len(ends) != 1 || ends[0].Data["status"] != "error" {
		t.Fatalf("task.end mismatch: %#v", ends)
	}
	errObj, ok := ends[0].Data["error"].(map[string]any)
	if !ok || errObj["kind"] != "task" || !strings.Contains(errObj["message"].(string), "boom") {
		t.Fatalf("structured task error mismatch: %#v", ends[0].Data)
	}
}

func TestUsageErrorIsJSONL(t *testing.T) {
	code, events := runCLI(t, "run", "--unknown")
	if code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if len(eventsOfType(events, "error")) == 0 || eventsOfType(events, "run.end")[0].Data["exit_code"] != float64(2) {
		t.Fatalf("usage events mismatch: %#v", events)
	}
}
