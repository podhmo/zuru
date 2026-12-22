package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	zuruevents "github.com/podhmo/zuru/internal/events"
)

type testEvent struct {
	Type         string         `json:"type"`
	Task         string         `json:"task"`
	SpanID       string         `json:"span_id"`
	ParentSpanID string         `json:"parent_span_id"`
	Data         map[string]any `json:"data"`
	V            int            `json:"v"`
	Seq          int            `json:"seq"`
	RunID        string         `json:"run_id"`
}

func decodeEvents(t *testing.T, b []byte) []testEvent {
	t.Helper()
	var out []testEvent
	for line := range bytes.SplitSeq(bytes.TrimSpace(b), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var ev testEvent
		if err := json.Unmarshal(line, &ev); err != nil {
			t.Fatalf("output line is not JSONL: %q: %v", line, err)
		}
		if ev.Type == "" || ev.V != zuruevents.SchemaVersion || ev.Seq == 0 || ev.RunID == "" {
			t.Fatalf("event lacks common fields: %s", line)
		}
		if len(out) != 0 && ev.Seq <= out[len(out)-1].Seq {
			t.Fatalf("event sequence is not increasing: previous=%d current=%d", out[len(out)-1].Seq, ev.Seq)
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

type observedWriter struct {
	mu     sync.Mutex
	buf    bytes.Buffer
	ch     chan struct{}
	once   sync.Once
	signal []byte
}

func (w *observedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, err := w.buf.Write(p)
	signal := w.signal
	if len(signal) == 0 {
		signal = []byte(`"type":"cmd.start"`)
	}
	if bytes.Contains(w.buf.Bytes(), signal) {
		w.once.Do(func() { close(w.ch) })
	}
	return n, err
}

func (w *observedWriter) bytes() []byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]byte(nil), w.buf.Bytes()...)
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

type failingEventLog struct {
	name string
}

var errEventLogWrite = errors.New("event log write failed")

func (f *failingEventLog) Write([]byte) (int, error) { return 0, errEventLogWrite }
func (f *failingEventLog) Close() error              { return nil }
func (f *failingEventLog) Name() string              { return f.name }

type failOnRunEndEventLog struct {
	name string
}

func (f *failOnRunEndEventLog) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte(`"type":"run.end"`)) {
		return 0, errEventLogWrite
	}
	return len(p), nil
}
func (f *failOnRunEndEventLog) Close() error { return nil }
func (f *failOnRunEndEventLog) Name() string { return f.name }

func runCLI(t *testing.T, args ...string) (int, []testEvent) {
	t.Helper()
	var buf bytes.Buffer
	code := runMain(context.Background(), args, &buf)
	return code, decodeEvents(t, buf.Bytes())
}

func runCLIOutput(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var buf bytes.Buffer
	code := runMain(context.Background(), args, &buf)
	return code, buf.String()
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
	end := eventsOfType(events, "run.end")[0]
	if end.Data["task_started_count"] != float64(0) {
		t.Fatalf("list task_started_count = %#v, want 0 because no task invocation starts", end.Data["task_started_count"])
	}
	if end.Data["task_info_count"] != float64(2) {
		t.Fatalf("list task_info_count = %#v, want 2", end.Data["task_info_count"])
	}
	if _, ok := end.Data["task_count"]; ok {
		t.Fatalf("ambiguous task_count should not be emitted: %#v", end.Data)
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
	if end.Data["task_started_count"] != float64(2) {
		t.Fatalf("task_started_count = %#v", end.Data["task_started_count"])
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

func TestTaskLogFormatsSlicesWithoutInternals(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

// Default logs slices.
func Default() {
    xs := []string{"x", "y"}
    task.Log("slice", xs)
    task.Log("ints", []int{1, 2})
    task.Log("nested", [][]string{{"a"}, {"b", "c"}})
}

// Many logs variadic strings.
func Many(tags ...string) { task.Log("variadic", tags) }
`,
	})
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "Default", "Many:x,y")
	if code != 0 {
		t.Fatalf("exit code = %d: %#v", code, events)
	}
	logs := eventsOfType(events, "log")
	if len(logs) != 4 {
		t.Fatalf("log count = %d: %#v", len(logs), logs)
	}
	want := []string{"slice [x y]", "ints [1 2]", "nested [[a] [b c]]", "variadic [x y]"}
	for i, ev := range logs {
		if ev.Data["message"] != want[i] {
			t.Fatalf("log %d message = %#v, want %q", i, ev.Data["message"], want[i])
		}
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

func TestCommandEffectsAreObservedWithoutDuplicatingScriptOutput(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import (
    "fmt"
    "os"
    "os/exec"
    "github.com/podhmo/zuru/task"
)

// Default runs commands.
func Default() error {
    if err := task.Sh("printf 'task-out\\n'; printf 'task-err\\n' >&2"); err != nil { return err }
    out, err := task.Output("sh", "-c", "printf 'captured\\n'")
    if err != nil { return err }
    task.Log("captured", out)
    cmd := exec.Command("sh", "-c", "printf 'direct-out\\n'; printf 'direct-err\\n' >&2")
    cmd.Stdout = os.Stdout
    cmd.Stderr = os.Stderr
    if err := cmd.Run(); err != nil { return err }
    fmt.Fprint(os.Stderr, "script-err\n")
    _, _ = os.Stdout.WriteString("direct-script-out\n")
    return nil
}
`,
	})
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("exit code = %d: %#v", code, events)
	}
	var stdout, stderr, script []string
	for _, ev := range events {
		switch ev.Type {
		case "cmd.stdout":
			stdout = append(stdout, ev.Data["text"].(string))
			if ev.Data["stream"] != "stdout" {
				t.Fatalf("bad cmd.stdout stream: %#v", ev.Data)
			}
		case "cmd.stderr":
			stderr = append(stderr, ev.Data["text"].(string))
		case "script.output":
			script = append(script, ev.Data["text"].(string))
		}
	}
	if strings.Join(stdout, ",") != "task-out,direct-out" {
		t.Fatalf("cmd.stdout = %v", stdout)
	}
	if strings.Join(stderr, ",") != "task-err,direct-err" {
		t.Fatalf("cmd.stderr = %v", stderr)
	}
	if strings.Join(script, ",") != "script-err\n,direct-script-out\n" {
		t.Fatalf("script.output = %q", script)
	}
	starts := eventsOfType(events, "cmd.start")
	if len(starts) != 3 {
		t.Fatalf("cmd.start count = %d", len(starts))
	}
	for _, ev := range starts {
		if ev.Task != "Default" || ev.Data["dry_run"] != false {
			t.Fatalf("cmd.start attribution mismatch: %#v", ev)
		}
	}
	end := eventsOfType(events, "run.end")[0]
	if end.Data["command_count"] != float64(3) {
		t.Fatalf("command_count = %#v", end.Data["command_count"])
	}
}

func TestBuiltinPrintOutputIsCaptured(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

// Default prints with the predeclared builtins.
func Default() {
    print("builtin-print")
    println("builtin-println")
}
`,
	})
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("exit code = %d: %#v", code, events)
	}
	outputs := eventsOfType(events, "script.output")
	if len(outputs) != 2 {
		t.Fatalf("script.output count = %d: %#v", len(outputs), outputs)
	}
	if outputs[0].Data["text"] != "builtin-print" || outputs[1].Data["text"] != "builtin-println\n" {
		t.Fatalf("builtin script.output mismatch: %#v", outputs)
	}
	for _, ev := range outputs {
		if ev.Data["stream"] != "stdout" {
			t.Fatalf("builtin output stream mismatch: %#v", ev)
		}
	}
}

func TestDependencyScriptOutputHasTaskAttribution(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import (
    "fmt"
    "os"

    "github.com/podhmo/zuru/task"
)

// A prints ordinary output through the task-aware surfaces.
func A() {
    fmt.Println("dep-a")
    os.Stdout.WriteString("dep-a-file\n")
    os.Stderr.WriteString("dep-a-err\n")
    print("dep-a-builtin\n")
    done := make(chan bool)
    go func() {
        fmt.Println("dep-a-child")
        done <- true
    }()
    <-done
}

// B prints ordinary output.
func B() { fmt.Println("dep-b") }

// Default runs dependencies in parallel.
func Default() { task.Deps(A, B); fmt.Println("root"); task.Log("done") }
`,
	})
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("exit code = %d: %#v", code, events)
	}
	wantTasks := map[string]string{
		"dep-a\n":         "A",
		"dep-a-file\n":    "A",
		"dep-a-err\n":     "A",
		"dep-a-builtin\n": "A",
		"dep-a-child\n":   "A",
		"dep-b\n":         "B",
		"root\n":          "Default",
	}
	seen := map[string]bool{}
	for _, ev := range eventsOfType(events, "script.output") {
		text, _ := ev.Data["text"].(string)
		wantTask, ok := wantTasks[text]
		if !ok {
			continue
		}
		seen[text] = true
		if ev.Task != wantTask || ev.SpanID == "" {
			t.Fatalf("ordinary script output attribution mismatch for %q: %#v", text, ev)
		}
		if wantTask != "Default" && ev.ParentSpanID == "" {
			t.Fatalf("dependency script output has no parent span: %#v", ev)
		}
	}
	if len(seen) != len(wantTasks) {
		t.Fatalf("dependency output events = %#v, want %#v", seen, wantTasks)
	}
	logs := eventsOfType(events, "log")
	if len(logs) != 1 || logs[0].Task != "Default" || logs[0].SpanID == "" {
		t.Fatalf("task.Log attribution mismatch: %#v", logs)
	}
}

func TestDryRunSkipsCommandsAndSelectedFileEffects(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import (
    "os"
    "os/exec"
    "github.com/podhmo/zuru/task"
)

// Default plans effects.
func Default() error {
    if err := task.Sh("echo hello"); err != nil { return err }
    cmd := exec.Command("sh", "-c", "touch created-by-command")
    cmd.Stdout = os.Stdout
    if err := cmd.Run(); err != nil { return err }
    if err := os.WriteFile("created-by-file", []byte("x"), 0644); err != nil { return err }
    return nil
}
`,
	})
	code, events := runCLI(t, "run", "--dry-run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("exit code = %d: %#v", code, events)
	}
	for _, name := range []string{"created-by-command", "created-by-file"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("%s exists or stat failed: %v", name, err)
		}
	}
	ends := eventsOfType(events, "cmd.end")
	if len(ends) != 2 || ends[0].Data["status"] != "skipped" || ends[1].Data["status"] != "skipped" {
		t.Fatalf("cmd.end dry-run statuses mismatch: %#v", ends)
	}
	effects := eventsOfType(events, "effect.end")
	if len(effects) != 1 || effects[0].Data["status"] != "skipped" {
		t.Fatalf("effect.end mismatch: %#v", effects)
	}
}

func TestObservedExecStartWaitEnvAndOutput(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import (
    "os"
    "os/exec"
    "github.com/podhmo/zuru/task"
)

// Default checks exec surface.
func Default() error {
    cmd := exec.Command("sh", "-c", "printf 'env:%s\\n' \"$FIXTURE_ENV\"")
    cmd.Env = []string{"FIXTURE_ENV=from-script"}
    cmd.Stdout = os.Stdout
    if err := cmd.Start(); err != nil { return err }
    if err := cmd.Wait(); err != nil { return err }
    out, err := exec.Command("sh", "-c", "printf captured").Output()
    if err != nil { return err }
    task.Log("out", string(out))
    return nil
}
`,
	})
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("exit code = %d: %#v", code, events)
	}
	stdout := eventsOfType(events, "cmd.stdout")
	if len(stdout) != 1 || stdout[0].Data["text"] != "env:from-script" {
		t.Fatalf("cmd.stdout mismatch: %#v", stdout)
	}
	logs := eventsOfType(events, "log")
	if len(logs) != 1 || logs[0].Data["message"] != "out captured" {
		t.Fatalf("captured output mismatch: %#v", logs)
	}
	starts := eventsOfType(events, "cmd.start")
	if len(starts) != 2 {
		t.Fatalf("cmd.start count = %d", len(starts))
	}
}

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

func TestMissingTaskfileDoesNotCreateRunRecordDirectories(t *testing.T) {
	root := t.TempDir()
	missing := filepath.Join(root, "missing", "nested")
	code, events := runCLI(t, "run", "-f", filepath.Join(missing, "Taskfile.go"))
	if code != 1 {
		t.Fatalf("exit code = %d, want load failure 1: %#v", code, events)
	}
	errors := eventsOfType(events, "error")
	if len(errors) == 0 || errors[0].Data["error"].(map[string]any)["kind"] != "load" {
		t.Fatalf("missing taskfile error kind mismatch: %#v", events)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("missing taskfile parent exists or stat failed unexpectedly: %v", err)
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

func TestRerunFailedRestoresCanonicalTaskArgs(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import (
    "errors"
    "github.com/podhmo/zuru/task"
)

// Deploy deploys with typed args.
func Deploy(env string, retries int, dryRun bool, tags []string) error {
    if task.Env("ZURU_TEST_FAIL") == "1" {
        return errors.New("boom")
    }
    return nil
}
`,
	})
	taskfile := filepath.Join(dir, "Taskfile.go")
	t.Setenv("ZURU_TEST_FAIL", "1")
	code, _ := runCLI(t, "run", "-f", taskfile, "--task-json", `{"name":"Deploy","args":["prod",2,true,["a","b"]]}`)
	if code != 1 {
		t.Fatalf("initial exit code = %d, want 1", code)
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
	wantArgs := []any{"prod", float64(2), true, []any{"a", "b"}}
	if !reflect.DeepEqual(starts[0].Data["args"], wantArgs) {
		t.Fatalf("rerun args = %#v, want %#v", starts[0].Data["args"], wantArgs)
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

func TestScanRerunFailedTasksRejectsInconsistentRecords(t *testing.T) {
	tests := []struct {
		name     string
		contents string
		want     string
	}{
		{
			name: "duplicate run start",
			contents: "{\"type\":\"run.start\",\"run_id\":\"a\",\"data\":{\"files\":[]}}\n" +
				"{\"type\":\"run.start\",\"run_id\":\"a\",\"data\":{\"files\":[]}}\n" +
				"{\"type\":\"run.end\",\"run_id\":\"a\",\"data\":{}}\n",
			want: "duplicate run.start",
		},
		{
			name: "event after run end",
			contents: "{\"type\":\"run.start\",\"run_id\":\"a\",\"data\":{\"files\":[]}}\n" +
				"{\"type\":\"run.end\",\"run_id\":\"a\",\"data\":{}}\n" +
				"{\"type\":\"run.start\",\"run_id\":\"b\",\"data\":{\"files\":[]}}\n",
			want: "after terminal run.end",
		},
		{
			name: "mixed run id",
			contents: "{\"type\":\"run.start\",\"run_id\":\"a\",\"data\":{\"files\":[]}}\n" +
				"{\"type\":\"task.start\",\"run_id\":\"b\",\"span_id\":\"s1\",\"data\":{\"name\":\"Build\",\"args\":[]}}\n" +
				"{\"type\":\"run.end\",\"run_id\":\"a\",\"data\":{}}\n",
			want: "mixes run ids",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "run.jsonl")
			if err := os.WriteFile(path, []byte(tc.contents), 0644); err != nil {
				t.Fatal(err)
			}
			if _, err := scanRerunFailedTasks(path); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("scan error = %v, want %q", err, tc.want)
			}
		})
	}
}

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

func TestShowRejectsCorruptRunRecordBeforeOutput(t *testing.T) {
	for _, formatArgs := range [][]string{{}, {"--format", "text"}} {
		t.Run(strings.Join(append([]string{"format"}, formatArgs...), "_"), func(t *testing.T) {
			dir := t.TempDir()
			recordDir := filepath.Join(dir, ".zuru", "runs")
			if err := os.MkdirAll(recordDir, 0755); err != nil {
				t.Fatal(err)
			}
			contents := "{\"type\":\"run.start\",\"data\":{}}\nnot-json\n"
			if err := os.WriteFile(filepath.Join(recordDir, "broken.jsonl"), []byte(contents), 0644); err != nil {
				t.Fatal(err)
			}
			args := append([]string{"show", "-f", filepath.Join(dir, "Taskfile.go"), "broken"}, formatArgs...)
			code, output := runCLIOutput(t, args...)
			if code != 1 {
				t.Fatalf("show exit code = %d, want 1, output=%q", code, output)
			}
			if strings.Contains(output, "run.start") {
				t.Fatalf("show emitted events before rejecting corrupt input: %q", output)
			}
		})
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

func TestQuietRunSuppressesSuccessfulOutput(t *testing.T) {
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

func TestQuietUsageErrorStaysQuiet(t *testing.T) {
	code, events := runCLI(t, "run", "--quiet", "--unknown")
	if code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if len(events) != 2 || events[0].Type != "error" || events[1].Type != "run.end" {
		t.Fatalf("quiet usage event types mismatch: %#v", events)
	}
}

func TestCommandFailureHasExitCode(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

// Fail fails through a command.
func Fail() error { return task.Run("sh", "-c", "exit 7") }
`,
	})
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "Fail")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	ends := eventsOfType(events, "cmd.end")
	if len(ends) != 1 || ends[0].Data["exit_code"] != float64(7) || ends[0].Data["status"] != "error" {
		t.Fatalf("cmd.end mismatch: %#v", ends)
	}
	errs := eventsOfType(events, "error")
	if len(errs) != 1 || errs[0].Data["error"].(map[string]any)["kind"] != "command" {
		t.Fatalf("command error kind mismatch: %#v", errs)
	}
}

func TestFailureDigestCollectorPropagatesStderrToAncestorTasks(t *testing.T) {
	collector := newFailureDigestCollector()
	observe := func(typ, spanID, parentSpanID, taskName string, data map[string]any) {
		t.Helper()
		line, err := json.Marshal(map[string]any{
			"type":           typ,
			"span_id":        spanID,
			"parent_span_id": parentSpanID,
			"task":           taskName,
			"data":           data,
		})
		if err != nil {
			t.Fatal(err)
		}
		collector.observe(append(line, '\n'))
	}
	observe("task.start", "s1", "", "Parent", nil)
	observe("task.start", "s2", "s1", "Dep", nil)
	observe("cmd.start", "s3", "s2", "Dep", nil)
	observe("cmd.stderr", "s3", "s2", "Dep", map[string]any{"text": "dependency-err"})
	observe("cmd.end", "s3", "s2", "Dep", map[string]any{"status": "error"})
	observe("task.end", "s2", "s1", "Dep", map[string]any{"status": "error"})
	observe("task.end", "s1", "", "Parent", map[string]any{"status": "error"})
	observe("task.end", "s4", "", "NoStderr", map[string]any{"status": "error"})

	entries := collector.entries()
	if len(entries) != 4 {
		t.Fatalf("digest entry count = %d, want 4: %#v", len(entries), entries)
	}
	for _, entry := range entries[:3] {
		tail := entry["stderr_tail"]
		if !reflect.DeepEqual(tail, []string{"dependency-err"}) {
			t.Fatalf("stderr tail mismatch for %v: %#v", entry["type"], tail)
		}
	}
	if !reflect.DeepEqual(entries[3]["stderr_tail"], []string{}) {
		t.Fatalf("empty stderr tail mismatch: %#v", entries[3]["stderr_tail"])
	}
	encoded, err := json.Marshal(entries[3])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"stderr_tail":[]`) {
		t.Fatalf("empty stderr tail should encode as an array: %s", encoded)
	}
}

func TestFailureDigestCollectorDropsFinishedSuccessfulSpans(t *testing.T) {
	collector := newFailureDigestCollector()
	observe := func(typ, spanID, parentSpanID string, data map[string]any) {
		t.Helper()
		line, err := json.Marshal(map[string]any{
			"type":           typ,
			"span_id":        spanID,
			"parent_span_id": parentSpanID,
			"data":           data,
		})
		if err != nil {
			t.Fatal(err)
		}
		collector.observe(append(line, '\n'))
	}
	observe("task.start", "task", "", nil)
	observe("cmd.start", "cmd", "task", nil)
	observe("cmd.stderr", "cmd", "task", map[string]any{"text": "success-output"})
	observe("cmd.end", "cmd", "task", map[string]any{"status": "ok"})
	observe("task.end", "task", "", map[string]any{"status": "ok"})

	if len(collector.stderrBySpan) != 0 {
		t.Fatalf("stderrBySpan retained finished spans: %#v", collector.stderrBySpan)
	}
	if len(collector.spans) != 0 {
		t.Fatalf("spans retained finished spans: %#v", collector.spans)
	}
	if entries := collector.entries(); len(entries) != 0 {
		t.Fatalf("successful spans produced failure digest entries: %#v", entries)
	}
}

func TestFailureDigestCollectorClosesEffectSpans(t *testing.T) {
	collector := newFailureDigestCollector()
	observe := func(typ, spanID, parentSpanID string) {
		t.Helper()
		line, err := json.Marshal(map[string]any{
			"type":           typ,
			"span_id":        spanID,
			"parent_span_id": parentSpanID,
			"data":           map[string]any{"status": "ok"},
		})
		if err != nil {
			t.Fatal(err)
		}
		collector.observe(append(line, '\n'))
	}
	observe("task.start", "task", "")
	observe("effect.start", "effect", "task")
	observe("effect.end", "effect", "task")
	observe("task.end", "task", "")

	if len(collector.spans) != 0 || len(collector.stderrBySpan) != 0 {
		t.Fatalf("collector retained closed effect spans: spans=%#v stderr=%#v", collector.spans, collector.stderrBySpan)
	}
}

func TestFailureDigestCollectorKeepsAncestorsUntilAsyncCommandEnds(t *testing.T) {
	collector := newFailureDigestCollector()
	observe := func(typ, spanID, parentSpanID, taskName string, data map[string]any) {
		t.Helper()
		line, err := json.Marshal(map[string]any{
			"type":           typ,
			"span_id":        spanID,
			"parent_span_id": parentSpanID,
			"task":           taskName,
			"data":           data,
		})
		if err != nil {
			t.Fatal(err)
		}
		collector.observe(append(line, '\n'))
	}
	observe("task.start", "parent", "", "Parent", nil)
	observe("task.start", "dep", "parent", "Dep", nil)
	observe("cmd.start", "cmd", "dep", "Dep", nil)
	observe("task.end", "dep", "parent", "Dep", map[string]any{"status": "error"})
	observe("cmd.stderr", "cmd", "dep", "Dep", map[string]any{"text": "late-err"})
	observe("cmd.end", "cmd", "dep", "Dep", map[string]any{"status": "error"})
	observe("task.end", "parent", "", "Parent", map[string]any{"status": "error"})

	entries := collector.entries()
	if len(entries) != 3 {
		t.Fatalf("digest entry count = %d, want 3: %#v", len(entries), entries)
	}
	parent := entries[2]
	if parent["task"] != "Parent" || !reflect.DeepEqual(parent["stderr_tail"], []string{"late-err"}) {
		t.Fatalf("parent digest entry mismatch: %#v", parent)
	}
	if len(collector.spans) != 0 || len(collector.stderrBySpan) != 0 {
		t.Fatalf("collector retained closed spans: spans=%#v stderr=%#v", collector.spans, collector.stderrBySpan)
	}
}

func TestRunEndIncludesFailureDigest(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

// Fail fails after writing stderr.
func Fail() error { return task.Run("sh", "-c", "printf 'err1\\nerr2\\n\\nerr4\\n' >&2; exit 7") }
`,
	})
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "Fail")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1: %#v", code, events)
	}
	end := eventsOfType(events, "run.end")[0]
	digestEvents, ok := end.Data["failure_digest"].([]any)
	if !ok || len(digestEvents) != 2 {
		t.Fatalf("failure_digest mismatch: %#v", end.Data["failure_digest"])
	}
	var commandEntry, taskEntry map[string]any
	for _, item := range digestEvents {
		entry := item.(map[string]any)
		switch entry["type"] {
		case "command":
			commandEntry = entry
		case "task":
			taskEntry = entry
		}
	}
	if commandEntry == nil || taskEntry == nil {
		t.Fatalf("failure_digest lacks command or task entry: %#v", digestEvents)
	}
	wantTail := []any{"err2", "", "err4"}
	if !reflect.DeepEqual(commandEntry["stderr_tail"], wantTail) {
		t.Fatalf("command stderr_tail = %#v, want %#v", commandEntry["stderr_tail"], wantTail)
	}
	if !reflect.DeepEqual(taskEntry["stderr_tail"], wantTail) {
		t.Fatalf("task stderr_tail = %#v, want %#v", taskEntry["stderr_tail"], wantTail)
	}
	cmdEnd := eventsOfType(events, "cmd.end")[0]
	taskEnd := eventsOfType(events, "task.end")[0]
	if commandEntry["span_id"] != cmdEnd.SpanID || taskEntry["span_id"] != taskEnd.SpanID {
		t.Fatalf("failure_digest span ids mismatch: command=%#v task=%#v cmdEnd=%#v taskEnd=%#v", commandEntry, taskEntry, cmdEnd, taskEnd)
	}
	if taskEntry["task"] != "Fail" {
		t.Fatalf("task digest entry mismatch: %#v", taskEntry)
	}
}

func TestOSExitIsNormalizedTaskFailure(t *testing.T) {
	for _, wantCode := range []int{0, 7} {
		t.Run(fmt.Sprint(wantCode), func(t *testing.T) {
			dir := writeFixture(t, map[string]string{
				"Taskfile.go": fmt.Sprintf(`//go:build task

package main

import (
    "fmt"
    "os"
)

// Default exits before returning.
func Default() {
    fmt.Println("before")
    defer fmt.Println("defer")
    os.Exit(%d)
    fmt.Println("after")
}
`, wantCode),
			})
			code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
			if code != 1 {
				t.Fatalf("exit code = %d, want normalized 1", code)
			}
			ends := eventsOfType(events, "task.end")
			if len(ends) != 1 || ends[0].Data["status"] != "error" {
				t.Fatalf("task.end mismatch: %#v", ends)
			}
			errObj := ends[0].Data["error"].(map[string]any)
			if errObj["kind"] != "exit" || errObj["requested_exit_code"] != float64(wantCode) {
				t.Fatalf("task error object mismatch: %#v", errObj)
			}
			runEnd := eventsOfType(events, "run.end")[0]
			if runEnd.Data["exit_code"] != float64(1) {
				t.Fatalf("run.end exit_code = %#v, want normalized 1", runEnd.Data["exit_code"])
			}
			var output []string
			for _, ev := range eventsOfType(events, "script.output") {
				output = append(output, strings.TrimSpace(ev.Data["text"].(string)))
			}
			joined := strings.Join(output, "\n")
			if !strings.Contains(joined, "before") || strings.Contains(joined, "defer") || strings.Contains(joined, "after") {
				t.Fatalf("os.Exit process semantics mismatch: output=%q", joined)
			}
		})
	}
}

func TestOSExitDependencyAttributesCauseAfterDrain(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import (
    "fmt"
    "os"
    "time"

    "github.com/podhmo/zuru/task"
)

// SlowDep keeps a subprocess alive.
func SlowDep() error {
    err := task.Run("sleep", "0.15")
    fmt.Println("slow-after-command")
    return err
}

// ExitDep exits while the sibling is active.
func ExitDep() { time.Sleep(50 * time.Millisecond); os.Exit(0) }

// Default runs the slow dependency before the exiting dependency.
func Default() error { task.Deps(SlowDep, ExitDep); return nil }
`,
	})
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 1 {
		t.Fatalf("exit code = %d, want normalized 1", code)
	}
	endByTask := map[string]testEvent{}
	for _, ev := range eventsOfType(events, "task.end") {
		endByTask[ev.Task] = ev
	}
	exitErr := endByTask["ExitDep"].Data["error"].(map[string]any)
	if exitErr["kind"] != "exit" || exitErr["requested_exit_code"] != float64(0) {
		t.Fatalf("causal dependency error mismatch: %#v", endByTask["ExitDep"])
	}
	if slowErr, ok := endByTask["SlowDep"].Data["error"].(map[string]any); !ok || slowErr["kind"] == "exit" {
		t.Fatalf("sibling should remain a process-exit victim, not the causal exit: %#v", endByTask["SlowDep"])
	}
	errs := eventsOfType(events, "error")
	if len(errs) != 1 {
		t.Fatalf("run error count = %d: %#v", len(errs), errs)
	}
	runErr := errs[0].Data["error"].(map[string]any)
	message := runErr["message"].(string)
	if runErr["kind"] != "dependency" || runErr["requested_exit_code"] != float64(0) || strings.Count(message, "dep ExitDep") != 1 {
		t.Fatalf("run error mismatch: %#v", runErr)
	}
	cmdEnds := eventsOfType(events, "cmd.end")
	if len(cmdEnds) != 1 || cmdEnds[0].Data["status"] != "ok" {
		t.Fatalf("sibling command lifecycle mismatch: %#v", cmdEnds)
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

func TestParallelDependenciesDedupAndAttributeEvents(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

var n int

// Setup prepares once.
func Setup() { task.Log("setup"); _ = task.Sh("printf setupcmd"); n++ }

// A uses setup.
func A() { task.Deps(Setup); task.Log("a", n) }

// B uses setup.
func B() { task.Deps(Setup); task.Log("b", n) }

// Default runs graph.
func Default() { task.Deps(A, B); task.Log("final", n) }
`,
	})
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	starts := eventsOfType(events, "task.start")
	counts := map[string]int{}
	for _, ev := range starts {
		counts[ev.Data["name"].(string)]++
	}
	if counts["Default"] != 1 || counts["A"] != 1 || counts["B"] != 1 || counts["Setup"] != 1 {
		t.Fatalf("task start counts = %#v", counts)
	}
	if got := len(eventsOfType(events, "task.skip")); got != 1 {
		t.Fatalf("task.skip count = %d, want 1", got)
	}
	if got := len(eventsOfType(events, "dep.edge")); got != 4 {
		t.Fatalf("dep.edge count = %d, want 4", got)
	}
	logs := eventsOfType(events, "log")
	if len(logs) != 4 {
		t.Fatalf("log count = %d: %#v", len(logs), logs)
	}
	last := logs[len(logs)-1]
	if last.Task != "Default" || last.Data["message"] != "final 1" {
		t.Fatalf("final log = %#v", last)
	}
	for _, ev := range logs {
		if ev.Task == "Setup" && ev.Data["message"] != "setup" {
			t.Fatalf("setup log mismatch: %#v", ev)
		}
	}
	if got := eventsOfType(events, "run.end")[0].Data["task_started_count"]; got != float64(4) {
		t.Fatalf("task_started_count = %#v, want 4", got)
	}
	var setupSpan string
	for _, ev := range starts {
		if ev.Data["name"] == "Setup" {
			setupSpan = ev.SpanID
		}
	}
	cmdStarts := eventsOfType(events, "cmd.start")
	if len(cmdStarts) != 1 || cmdStarts[0].Task != "Setup" || cmdStarts[0].ParentSpanID != setupSpan {
		t.Fatalf("dependency command attribution mismatch: span=%q starts=%#v", setupSpan, cmdStarts)
	}
	if got := eventsOfType(events, "cmd.stdout"); len(got) != 1 || got[0].Data["text"] != "setupcmd" {
		t.Fatalf("dependency command stdout mismatch: %#v", got)
	}
}

func TestParallelDependencyFailureWaitsForStartedSiblings(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import (
    "errors"
    "github.com/podhmo/zuru/task"
)

// Fail fails after Slow has started.
func Fail() error {
    _ = task.Sh("sleep 0.05")
    return errors.New("boom")
}

// Slow runs a shell child to completion.
func Slow() { _ = task.Sh("sleep 0.4 & echo $! > slow.pid; printf 'start\\n'; wait") }

// Default runs both dependencies.
func Default() { task.Deps(Fail, Slow) }
`,
	})
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 1 {
		t.Fatalf("exit code = %d, want 1: %#v", code, events)
	}
	var slowTaskEnd *testEvent
	for i := range events {
		if events[i].Type == "task.end" && events[i].Task == "Slow" {
			slowTaskEnd = &events[i]
		}
	}
	if slowTaskEnd == nil || slowTaskEnd.Data["status"] != "ok" {
		t.Fatalf("Slow task.end missing or not ok: %#v", eventsOfType(events, "task.end"))
	}
	cmdEnds := eventsOfType(events, "cmd.end")
	var slowCmdEnd *testEvent
	for i := range cmdEnds {
		if cmdEnds[i].Task == "Slow" {
			slowCmdEnd = &cmdEnds[i]
		}
	}
	if slowCmdEnd == nil || slowCmdEnd.Data["status"] != "ok" || slowCmdEnd.Data["exit_code"] != float64(0) {
		t.Fatalf("Slow cmd.end missing or not ok: %#v", cmdEnds)
	}
	runEnd := eventsOfType(events, "run.end")
	if len(runEnd) != 1 || slowTaskEnd.Seq >= runEnd[0].Seq {
		t.Fatalf("Slow task did not finish before run.end: slow=%#v run=%#v", slowTaskEnd, runEnd)
	}

	pidBytes, err := os.ReadFile(filepath.Join(dir, "slow.pid"))
	if err != nil {
		t.Fatalf("slow.pid was not written: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(pidBytes)))
	if err != nil {
		t.Fatalf("slow.pid is not a pid: %q", pidBytes)
	}
	if alive, supported := processAlive(pid); supported && alive {
		t.Fatalf("Slow shell child process %d is still alive", pid)
	}
}

func TestParallelDependencyFailureUsesArgumentOrderAfterDrain(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

// FirstFailsLater exits with 7 after a short delay.
func FirstFailsLater() error { return task.Run("sh", "-c", "sleep 0.15; exit 7") }

// SecondFailsFast exits with 8 immediately.
func SecondFailsFast() error { return task.Run("sh", "-c", "exit 8") }

// Default runs two failing dependencies.
func Default() error { task.Deps(FirstFailsLater, SecondFailsFast); return nil }
`,
	})
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	errs := eventsOfType(events, "error")
	if len(errs) != 1 {
		t.Fatalf("run-level error count = %d: %#v", len(errs), errs)
	}
	message := errs[0].Data["error"].(map[string]any)["message"].(string)
	if !strings.Contains(message, "exit status 7") || strings.Contains(message, "exit status 8") {
		t.Fatalf("dependency error should use the first failing dependency after drain: %q", message)
	}
	endStatus := map[string]string{}
	for _, ev := range eventsOfType(events, "task.end") {
		endStatus[ev.Task] = ev.Data["status"].(string)
	}
	if endStatus["FirstFailsLater"] != "error" || endStatus["SecondFailsFast"] != "error" {
		t.Fatalf("both failing dependencies should close lifecycle: %#v", endStatus)
	}
}

func TestSerialDepsRunInOrder(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

var order string

// One is first.
func One() { order += "1" }

// Two is second.
func Two() { order += "2" }

// Default runs serially.
func Default() { task.SerialDeps(One, Two); task.Log("order", order) }
`,
	})
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	logs := eventsOfType(events, "log")
	if len(logs) != 1 || logs[0].Data["message"] != "order 12" {
		t.Fatalf("serial order logs mismatch: %#v", logs)
	}
	edges := eventsOfType(events, "dep.edge")
	if len(edges) != 2 || edges[0].Data["mode"] != "serial" || edges[1].Data["mode"] != "serial" {
		t.Fatalf("serial dep.edge mismatch: %#v", edges)
	}
}

func TestDependencyFunctionArgsAndCycleError(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

// Setup prepares with args.
func Setup(env string, replicas int) { task.Log("setup", env, replicas) }

// Default runs graph.
func Default() { task.Deps(task.F(Setup, "prod", 1), task.F(Setup, "prod", 1), task.F(Setup, "dev", 2)) }
`,
	})
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	starts := eventsOfType(events, "task.start")
	setupStarts := 0
	for _, ev := range starts {
		if ev.Data["name"] == "Setup" {
			setupStarts++
		}
	}
	if setupStarts != 2 {
		t.Fatalf("Setup start count = %d, want 2", setupStarts)
	}
	if got := len(eventsOfType(events, "task.skip")); got != 1 {
		t.Fatalf("task.skip count = %d, want 1", got)
	}
	var prodStart *testEvent
	for i := range starts {
		if starts[i].Data["name"] == "Setup" && reflect.DeepEqual(starts[i].Data["args"], []any{"prod", float64(1)}) {
			prodStart = &starts[i]
		}
	}
	if prodStart == nil {
		t.Fatalf("canonical dependency args missing: %#v", starts)
	}
	var edgeArgs []any
	for _, ev := range eventsOfType(events, "dep.edge") {
		if ev.Data["dependency_task"] == "Setup" {
			edgeArgs = append(edgeArgs, ev.Data["args"])
		}
	}
	wantEdgeArgs := []any{[]any{"prod", float64(1)}, []any{"prod", float64(1)}, []any{"dev", float64(2)}}
	if !reflect.DeepEqual(edgeArgs, wantEdgeArgs) {
		t.Fatalf("dep.edge args = %#v, want %#v", edgeArgs, wantEdgeArgs)
	}
	var firstEdgeKey string
	for _, ev := range eventsOfType(events, "dep.edge") {
		if ev.Data["dependency_task"] == "Setup" {
			firstEdgeKey, _ = ev.Data["key"].(string)
			break
		}
	}
	if firstEdgeKey == "" || prodStart.Data["key"] != firstEdgeKey {
		t.Fatalf("dependency task.start key = %#v, want first edge key %#v", prodStart.Data["key"], firstEdgeKey)
	}

	dir = writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

// A depends on B.
func A() { task.Deps(B) }

// B depends on A.
func B() { task.Deps(A) }

// Default starts cycle.
func Default() { task.Deps(A) }
`,
	})
	code, events = runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 1 {
		t.Fatalf("cycle exit code = %d, want 1", code)
	}
	errs := eventsOfType(events, "error")
	if len(errs) != 1 || !strings.Contains(errs[0].Data["error"].(map[string]any)["message"].(string), "dependency cycle") {
		t.Fatalf("cycle error mismatch: %#v", errs)
	}
	if errs[0].Data["error"].(map[string]any)["kind"] != "dependency" {
		t.Fatalf("dependency error kind mismatch: %#v", errs[0].Data)
	}
}

func TestCancellationClosesDependencyTaskAsCancelled(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

// Dep sleeps.
func Dep() error { return task.Sh("sleep 5 & printf 'start\\n'; wait") }

// Default runs the dependency.
func Default() { task.Deps(Dep) }
`,
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := &observedWriter{ch: make(chan struct{}), signal: []byte(`"type":"cmd.stdout"`)}
	done := make(chan int, 1)
	go func() { done <- runMain(ctx, []string{"run", "-f", filepath.Join(dir, "Taskfile.go")}, w) }()
	select {
	case <-w.ch:
	case <-time.After(3 * time.Second):
		t.Fatal("cmd.stdout was not observed")
	}
	cancel()
	var code int
	select {
	case code = <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("runMain did not finish promptly after cancellation")
	}
	if code != 130 {
		t.Fatalf("exit code = %d, want 130", code)
	}
	events := decodeEvents(t, w.bytes())
	var depEnd *testEvent
	for i := range events {
		if events[i].Type == "task.end" && events[i].Task == "Dep" {
			depEnd = &events[i]
		}
	}
	if depEnd == nil || depEnd.Data["status"] != "cancelled" {
		t.Fatalf("dependency task.end missing or not cancelled: %#v", eventsOfType(events, "task.end"))
	}
	runEnd := eventsOfType(events, "run.end")[0]
	if _, ok := runEnd.Data["failure_digest"]; ok {
		t.Fatalf("cancelled run should omit failure_digest: %#v", runEnd.Data)
	}
}

func TestCancellationClosesTaskCommandAndRun(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

// Default sleeps.
func Default() error { return task.Sh("sleep 5 & echo $! > sleep.pid; printf 'start\\n'; wait") }
`,
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := &observedWriter{ch: make(chan struct{}), signal: []byte(`"type":"cmd.stdout"`)}
	done := make(chan int, 1)
	go func() { done <- runMain(ctx, []string{"run", "-f", filepath.Join(dir, "Taskfile.go")}, w) }()
	select {
	case <-w.ch:
	case <-time.After(3 * time.Second):
		t.Fatal("cmd.stdout was not observed")
	}
	cancel()
	var code int
	select {
	case code = <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("runMain did not finish promptly after cancellation")
	}
	if code != 130 {
		t.Fatalf("exit code = %d, want 130", code)
	}
	events := decodeEvents(t, w.bytes())
	statusOf := func(typ string) []string {
		var out []string
		for _, ev := range eventsOfType(events, typ) {
			if s, ok := ev.Data["status"].(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	if got := statusOf("cmd.end"); len(got) != 1 || got[0] != "cancelled" {
		t.Fatalf("cmd.end statuses = %#v", got)
	}
	if got := statusOf("task.end"); len(got) != 1 || got[0] != "cancelled" {
		t.Fatalf("task.end statuses = %#v", got)
	}
	if got := statusOf("run.end"); len(got) != 1 || got[0] != "cancelled" {
		t.Fatalf("run.end statuses = %#v", got)
	}
	errs := eventsOfType(events, "error")
	if len(errs) != 1 || errs[0].Data["error"].(map[string]any)["kind"] != "cancelled" {
		t.Fatalf("cancellation error mismatch: %#v", errs)
	}

	pidBytes, err := os.ReadFile(filepath.Join(dir, "sleep.pid"))
	if err != nil {
		t.Fatalf("sleep.pid was not written: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(pidBytes)))
	if err != nil {
		t.Fatalf("sleep.pid is not a pid: %q", pidBytes)
	}
	if _, supported := processAlive(pid); supported {
		exited := false
		for range 50 {
			alive, _ := processAlive(pid)
			if !alive {
				exited = true
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if !exited {
			t.Fatalf("shell grandchild process %d is still alive", pid)
		}
	}
}

func TestCommandRecordReplayAndStrictUnmatched(t *testing.T) {
	fixture := `//go:build task

package main

import (
    "os"
    "os/exec"

    "github.com/podhmo/zuru/task"
)

// Default branches on captured output.
func Default() error {
    out, err := task.Output("sh", "-c", "if [ -f sentinel ]; then printf again; else touch sentinel; printf first; fi")
    if err != nil { return err }
    if out == "first" { task.Log("branch", "yes") } else { task.Log("branch", "no") }
    cmd := exec.Command("sh", "-c", "printf visible")
    cmd.Stdout = os.Stdout
    return cmd.Run()
}
`
	dir := writeFixture(t, map[string]string{"Taskfile.go": fixture})
	trace := filepath.Join(dir, "trace.jsonl")
	code, _ := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "--record-commands", trace)
	if code != 0 {
		t.Fatalf("record exit code = %d", code)
	}
	traceBytes, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSpace(traceBytes), []byte("\n"))
	if len(lines) != 2 {
		t.Fatalf("trace entry count = %d, want 2: %s", len(lines), traceBytes)
	}
	var first map[string]any
	if err := json.Unmarshal(lines[0], &first); err != nil {
		t.Fatal(err)
	}
	if first["v"].(float64) != 2 || first["type"] != "command" || first["stdout"] != "first" || first["exit_code"].(float64) != 0 || first["occurrence"].(float64) != 1 {
		t.Fatalf("first trace entry mismatch: %#v", first)
	}

	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "--replay-commands", trace)
	if code != 0 {
		t.Fatalf("replay exit code = %d", code)
	}
	logs := eventsOfType(events, "log")
	if len(logs) != 1 || logs[0].Data["message"] != "branch yes" {
		t.Fatalf("replay branch mismatch: %#v", logs)
	}
	stdout := eventsOfType(events, "cmd.stdout")
	if len(stdout) != 1 || stdout[0].Data["text"] != "visible" {
		t.Fatalf("replay stdout mismatch: %#v", stdout)
	}
	cmdStarts := eventsOfType(events, "cmd.start")
	if len(cmdStarts) != 2 || cmdStarts[0].Data["command_mode"] != "replay" {
		t.Fatalf("replay command_mode mismatch: %#v", cmdStarts)
	}

	changed := strings.Replace(fixture, "printf first; fi", "printf changed; fi", 1)
	if err := os.WriteFile(filepath.Join(dir, "Taskfile.go"), []byte(changed), 0644); err != nil {
		t.Fatal(err)
	}
	code, events = runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "--replay-commands", trace)
	if code != 1 {
		t.Fatalf("unmatched replay exit code = %d, want 1", code)
	}
	ends := eventsOfType(events, "cmd.end")
	if len(ends) != 1 {
		t.Fatalf("unmatched cmd.end count = %d", len(ends))
	}
	errObj := ends[0].Data["error"].(map[string]any)
	if errObj["kind"] != "replay" || !strings.Contains(errObj["message"].(string), "unmatched") {
		t.Fatalf("unmatched replay error mismatch: %#v", errObj)
	}
}

func TestCommandTraceReplayUsesPortableTaskfileRelativeDir(t *testing.T) {
	fixture := `//go:build task

package main

import "github.com/podhmo/zuru/task"

// Default branches on captured output.
func Default() error {
    out, err := task.Output("sh", "-c", "printf first")
    if err != nil { return err }
    if out == "first" { task.Log("branch", "yes") } else { task.Log("branch", "no") }
    return nil
}
`
	firstDir := writeFixture(t, map[string]string{"Taskfile.go": fixture})
	firstTrace := filepath.Join(firstDir, "trace.jsonl")
	code, _ := runCLI(t, "run", "-f", filepath.Join(firstDir, "Taskfile.go"), "--record-commands", firstTrace)
	if code != 0 {
		t.Fatalf("record exit code = %d", code)
	}
	traceBytes, err := os.ReadFile(firstTrace)
	if err != nil {
		t.Fatal(err)
	}
	var rec map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(traceBytes), &rec); err != nil {
		t.Fatal(err)
	}
	if rec["dir_rel"] != "." {
		t.Fatalf("recorded dir_rel = %#v, want .: %s", rec["dir_rel"], traceBytes)
	}

	secondDir := writeFixture(t, map[string]string{"Taskfile.go": fixture})
	secondTrace := filepath.Join(secondDir, "trace.jsonl")
	if err := os.WriteFile(secondTrace, traceBytes, 0644); err != nil {
		t.Fatal(err)
	}
	code, events := runCLI(t, "run", "-f", filepath.Join(secondDir, "Taskfile.go"), "--replay-commands", secondTrace)
	if code != 0 {
		t.Fatalf("portable replay exit code = %d: %#v", code, events)
	}
	logs := eventsOfType(events, "log")
	if len(logs) != 1 || logs[0].Data["message"] != "branch yes" {
		t.Fatalf("portable replay branch mismatch: %#v", logs)
	}
}

func TestModuleLessRunUsesTaskfileCwdAndVersionMetadata(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import (
    "os"
    "github.com/podhmo/zuru/task"
)

// Default writes relative.
func Default() error { return os.WriteFile("created.txt", []byte("x"), 0644) }
`,
	})
	if err := os.Remove(filepath.Join(dir, "go.mod")); err != nil {
		t.Fatal(err)
	}
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	if _, err := os.Stat(filepath.Join(dir, "created.txt")); err != nil {
		t.Fatalf("relative file was not created in Taskfile dir: %v", err)
	}
	start := eventsOfType(events, "run.start")[0]
	if start.Data["zuru"] == "" || start.Data["minigo"] == "" || start.Data["go"] == "" {
		t.Fatalf("version metadata missing: %#v", start.Data)
	}
}

func TestIndependentRunsDoNotShareSessionState(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

var n int

// Default increments state.
func Default() { n++; task.Log("n", n) }
`,
	})
	for i := range 2 {
		code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
		if code != 0 {
			t.Fatalf("run %d exit code = %d", i, code)
		}
		logs := eventsOfType(events, "log")
		if len(logs) != 1 || logs[0].Data["message"] != "n 1" {
			t.Fatalf("run %d did not start with fresh state: %#v", i, logs)
		}
	}
}

func TestListDoesNotExecutePackageInitButRunDoes(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

var _ = noise()

func noise() int { task.Log("init-noise"); return 0 }

// Default runs.
func Default() { task.Log("task") }
`,
	})
	code, events := runCLI(t, "list", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("list exit code = %d", code)
	}
	if got := len(eventsOfType(events, "log")); got != 0 {
		t.Fatalf("list executed package init: %#v", eventsOfType(events, "log"))
	}
	code, events = runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("run exit code = %d", code)
	}
	messages := []string{}
	for _, ev := range eventsOfType(events, "log") {
		messages = append(messages, ev.Data["message"].(string))
	}
	if strings.Join(messages, ",") != "init-noise,task" {
		t.Fatalf("run init/log messages = %#v", messages)
	}
}

func TestTaskLogRendersNilLikeGo(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

// Default logs nil values.
func Default() error { var err error; task.Log("nilerr", err); task.Log("nil", nil); return nil }
`,
	})
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	logs := eventsOfType(events, "log")
	if len(logs) != 2 || logs[0].Data["message"] != "nilerr <nil>" || logs[1].Data["message"] != "nil <nil>" {
		t.Fatalf("nil log rendering mismatch: %#v", logs)
	}
}

func TestCommandReplayPreservesNonzeroExitAndStderr(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

// Default fails.
func Default() error { return task.Sh("printf problem >&2; exit 7") }
`,
	})
	trace := filepath.Join(dir, "trace.jsonl")
	code, _ := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "--record-commands", trace)
	if code != 1 {
		t.Fatalf("record exit code = %d, want 1", code)
	}
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "--replay-commands", trace)
	if code != 1 {
		t.Fatalf("replay exit code = %d, want 1", code)
	}
	ends := eventsOfType(events, "cmd.end")
	if len(ends) != 1 {
		t.Fatalf("cmd.end count = %d", len(ends))
	}
	data := ends[0].Data
	if data["status"] != "error" || data["exit_code"].(float64) != 7 || data["stderr_bytes"].(float64) != 7 {
		t.Fatalf("replayed failure cmd.end mismatch: %#v", data)
	}
}

func TestCommandReplayPreservesCombinedOutputBytes(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import (
    "os/exec"
    "github.com/podhmo/zuru/task"
)

// Default logs combined output.
func Default() error {
    out, err := exec.Command("sh", "-c", "printf out1; printf err1 >&2; printf out2; printf err2 >&2").CombinedOutput()
    if err != nil { return err }
    task.Log("combined", string(out))
    return nil
}
`,
	})
	trace := filepath.Join(dir, "trace.jsonl")
	code, _ := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "--record-commands", trace)
	if code != 0 {
		t.Fatalf("record exit code = %d", code)
	}
	traceBytes, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	var rec struct {
		Combined string `json:"combined"`
		Capture  string `json:"capture"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(traceBytes), &rec); err != nil {
		t.Fatal(err)
	}
	if rec.Capture != "combined" || rec.Combined == "" {
		t.Fatalf("combined trace mismatch: %#v", rec)
	}
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "--replay-commands", trace)
	if code != 0 {
		t.Fatalf("replay exit code = %d", code)
	}
	logs := eventsOfType(events, "log")
	if len(logs) != 1 || logs[0].Data["message"] != "combined "+rec.Combined {
		t.Fatalf("combined replay mismatch: log=%#v trace=%q", logs, rec.Combined)
	}
}

func TestUnsupportedExecCmdSurfaceFailsExplicitly(t *testing.T) {
	for _, tc := range []struct {
		name string
		expr string
		want string
	}{
		{name: "process field", expr: `task.Log("process", cmd.Process)`, want: "no member Process"},
		{name: "stdout pipe", expr: `_, err := cmd.StdoutPipe(); task.Log("pipeerr", err)`, want: "no member StdoutPipe"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := writeFixture(t, map[string]string{
				"Taskfile.go": `//go:build task

package main

import (
    "os/exec"
    "github.com/podhmo/zuru/task"
)

// Default inspects unsupported surface.
func Default() { cmd := exec.Command("sh", "-c", "true"); ` + tc.expr + ` }
`,
			})
			code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
			if code != 1 {
				t.Fatalf("exit code = %d, want 1", code)
			}
			errs := eventsOfType(events, "error")
			if len(errs) != 1 || !strings.Contains(errs[0].Data["error"].(map[string]any)["message"].(string), tc.want) {
				t.Fatalf("unsupported surface error mismatch: %#v", errs)
			}
		})
	}
}

func TestTypedTaskArgs(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import (
    "strings"
    "github.com/podhmo/zuru/task"
)

// Deploy deploys with typed scalar args.
func Deploy(env string, replicas int, dry bool) { task.Log(env, replicas, dry) }

// Join joins variadic strings.
func Join(parts ...string) { task.Log(strings.Join(parts, ",")) }

// Names joins a string slice.
func Names(xs []string) { task.Log(strings.Join(xs, ",")) }
`,
	})
	t.Run("positional scalar conversion", func(t *testing.T) {
		code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "Deploy:prod,3,true")
		if code != 0 {
			t.Fatalf("exit code = %d: %#v", code, events)
		}
		logs := eventsOfType(events, "log")
		if len(logs) != 1 || logs[0].Data["message"] != "prod 3 true" {
			t.Fatalf("typed positional log mismatch: %#v", logs)
		}
	})
	t.Run("variadic positional", func(t *testing.T) {
		code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "Join:a,b,c")
		if code != 0 {
			t.Fatalf("exit code = %d: %#v", code, events)
		}
		logs := eventsOfType(events, "log")
		if len(logs) != 1 || logs[0].Data["message"] != "a,b,c" {
			t.Fatalf("variadic log mismatch: %#v", logs)
		}
	})
	t.Run("json args string slice", func(t *testing.T) {
		code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "--task-json", `{"name":"Names","args":[["a","b"]]}`)
		if code != 0 {
			t.Fatalf("exit code = %d: %#v", code, events)
		}
		logs := eventsOfType(events, "log")
		if len(logs) != 1 || logs[0].Data["message"] != "a,b" {
			t.Fatalf("slice log mismatch: %#v", logs)
		}
	})
	t.Run("json params", func(t *testing.T) {
		code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "--task-json", `{"name":"Deploy","params":{"dry":true,"replicas":2,"env":"prod"}}`)
		if code != 0 {
			t.Fatalf("exit code = %d: %#v", code, events)
		}
		logs := eventsOfType(events, "log")
		if len(logs) != 1 || logs[0].Data["message"] != "prod 2 true" {
			t.Fatalf("params log mismatch: %#v", logs)
		}
	})
}

func TestTaskStartArgsUseCanonicalTypedRepresentation(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

// Deploy deploys with typed scalar args.
func Deploy(env string, replicas int, dry bool) {}

// Join joins variadic strings.
func Join(parts ...string) {}

// Names accepts a string slice.
func Names(xs []string) {}
`,
	})
	for _, tc := range []struct {
		name string
		args []string
		want []any
	}{
		{name: "positional scalars", args: []string{"Deploy:prod,3,true"}, want: []any{"prod", float64(3), true}},
		{name: "json ordered scalars", args: []string{"--task-json", `{"name":"Deploy","args":["prod",3,true]}`}, want: []any{"prod", float64(3), true}},
		{name: "json named scalars", args: []string{"--task-json", `{"name":"Deploy","params":{"dry":true,"replicas":3,"env":"prod"}}`}, want: []any{"prod", float64(3), true}},
		{name: "positional variadic", args: []string{"Join:a,b"}, want: []any{"a", "b"}},
		{name: "json ordered variadic", args: []string{"--task-json", `{"name":"Join","args":["a","b"]}`}, want: []any{"a", "b"}},
		{name: "json named variadic", args: []string{"--task-json", `{"name":"Join","params":{"parts":["a","b"]}}`}, want: []any{"a", "b"}},
		{name: "json string slice", args: []string{"--task-json", `{"name":"Names","args":[["a","b"]]}`}, want: []any{[]any{"a", "b"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"run", "-f", filepath.Join(dir, "Taskfile.go")}, tc.args...)
			code, events := runCLI(t, args...)
			if code != 0 {
				t.Fatalf("exit code = %d: %#v", code, events)
			}
			starts := eventsOfType(events, "task.start")
			if len(starts) != 1 {
				t.Fatalf("task.start count = %d: %#v", len(starts), starts)
			}
			if got := starts[0].Data["args"]; !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("task.start args = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestTypedTaskArgUsageErrors(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

// Deploy deploys with typed scalar args.
func Deploy(env string, replicas int, dry bool) {}
`,
	})
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{name: "missing", args: []string{"--task-json", `{"name":"Deploy","params":{"env":"prod","replicas":1}}`}, want: "missing required parameter"},
		{name: "unknown", args: []string{"--task-json", `{"name":"Deploy","params":{"env":"prod","replicas":1,"dry":true,"extra":1}}`}, want: "no parameter"},
		{name: "duplicate", args: []string{"--task-json", `{"name":"Deploy","params":{"env":"prod","env":"eu","replicas":1,"dry":true}}`}, want: "duplicate param"},
		{name: "conversion", args: []string{"Deploy:prod,not-int,true"}, want: "cannot parse"},
		{name: "args and params", args: []string{"--task-json", `{"name":"Deploy","args":["prod",1,true],"params":{"env":"prod","replicas":1,"dry":true}}`}, want: "cannot be combined"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"run", "-f", filepath.Join(dir, "Taskfile.go")}, tc.args...)
			code, events := runCLI(t, args...)
			if code != 2 {
				t.Fatalf("exit code = %d, want 2: %#v", code, events)
			}
			errs := eventsOfType(events, "error")
			if len(errs) != 1 {
				t.Fatalf("error event count = %d: %#v", len(errs), events)
			}
			errObj := errs[0].Data["error"].(map[string]any)
			if errObj["kind"] != "usage" || !strings.Contains(errObj["message"].(string), tc.want) {
				t.Fatalf("usage error mismatch: %#v", errObj)
			}
		})
	}
}

func TestLoadErrorTaxonomy(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  string
		want string
	}{
		{name: "parse", src: `//go:build task

package main

// Broken parse.
func Broken( {
`, want: "expected"},
		{name: "duplicate symbol", src: `//go:build task

package main

// Broken duplicates.
func Broken() {}
func Broken() {}
`, want: "redeclared"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := writeFixture(t, map[string]string{"Taskfile.go": tc.src})
			code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "Broken")
			if code != 1 {
				t.Fatalf("exit code = %d, want 1: %#v", code, events)
			}
			errs := eventsOfType(events, "error")
			if len(errs) != 1 {
				t.Fatalf("error count = %d: %#v", len(errs), events)
			}
			errObj := errs[0].Data["error"].(map[string]any)
			if errObj["kind"] != "load" || !strings.Contains(errObj["message"].(string), tc.want) {
				t.Fatalf("load error mismatch: %#v", errObj)
			}
		})
	}
}

func TestErrorTaxonomyKinds(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "errors"

// Fail returns a task error.
func Fail() error { return errors.New("boom") }

// Panic panics.
func Panic() { panic("boom") }

// Trap references an undefined helper.
func Trap() { missingHelper() }
`,
	})
	for _, tc := range []struct {
		task     string
		kind     string
		trapCode string
	}{
		{task: "Fail", kind: "task"},
		{task: "Panic", kind: "panic"},
		{task: "Trap", kind: "trap", trapCode: "MG-UNDEF"},
	} {
		t.Run(tc.task, func(t *testing.T) {
			code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), tc.task)
			if code != 1 {
				t.Fatalf("exit code = %d, want 1: %#v", code, events)
			}
			ends := eventsOfType(events, "task.end")
			if len(ends) != 1 {
				t.Fatalf("task.end count = %d: %#v", len(ends), events)
			}
			errObj := ends[0].Data["error"].(map[string]any)
			if errObj["kind"] != tc.kind {
				t.Fatalf("kind = %#v, want %s: %#v", errObj["kind"], tc.kind, errObj)
			}
			if tc.trapCode != "" && errObj["trap_code"] != tc.trapCode {
				t.Fatalf("trap_code = %#v, want %s: %#v", errObj["trap_code"], tc.trapCode, errObj)
			}
		})
	}
}

func TestTaskOutputTrimsOneTrailingNewline(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

// Default logs captured output.
func Default() error {
    out, err := task.Output("printf", "a\n\n")
    if err != nil { return err }
    task.Log("len", len(out), int(out[len(out)-1]))
    return nil
}
`,
	})
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("exit code = %d: %#v", code, events)
	}
	logs := eventsOfType(events, "log")
	if len(logs) != 1 || logs[0].Data["message"] != "len 2 10" {
		t.Fatalf("output newline mismatch: %#v", logs)
	}
}

func TestCommandReplayRejectsUnconsumedFixture(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "os/exec"

// Default runs one command while recording.
func Default() error { return exec.Command("printf", "x").Run() }
`,
	})
	trace := filepath.Join(dir, "trace.jsonl")
	code, _ := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "--record-commands", trace)
	if code != 0 {
		t.Fatalf("record exit code = %d", code)
	}
	if err := os.WriteFile(filepath.Join(dir, "Taskfile.go"), []byte(`//go:build task

package main

// Default runs no commands.
func Default() error { return nil }
`), 0644); err != nil {
		t.Fatal(err)
	}
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "--replay-commands", trace)
	if code != 1 {
		t.Fatalf("unconsumed replay exit code = %d, want 1", code)
	}
	errs := eventsOfType(events, "error")
	if len(errs) == 0 {
		t.Fatalf("unconsumed replay error missing")
	}
	errObj := errs[len(errs)-1].Data["error"].(map[string]any)
	if errObj["kind"] != "replay" || !strings.Contains(errObj["message"].(string), "unconsumed") {
		t.Fatalf("unconsumed replay error mismatch: %#v", errObj)
	}
}

func TestCommandReplayKeyIncludesExplicitEnv(t *testing.T) {
	fixture := func(env string) string {
		return `//go:build task

package main

import "os/exec"

// Default runs with explicit env.
func Default() error {
    cmd := exec.Command("printf", "x")
    cmd.Env = []string{` + env + `}
    return cmd.Run()
}
`
	}
	dir := writeFixture(t, map[string]string{"Taskfile.go": fixture(`"B=2", "A=1"`)})
	trace := filepath.Join(dir, "trace.jsonl")
	code, _ := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "--record-commands", trace)
	if code != 0 {
		t.Fatalf("record exit code = %d", code)
	}
	// Reordering the same explicit environment is canonical and still matches.
	if err := os.WriteFile(filepath.Join(dir, "Taskfile.go"), []byte(fixture(`"A=1", "B=2"`)), 0644); err != nil {
		t.Fatal(err)
	}
	code, _ = runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "--replay-commands", trace)
	if code != 0 {
		t.Fatalf("canonical env replay exit code = %d", code)
	}
	if err := os.WriteFile(filepath.Join(dir, "Taskfile.go"), []byte(fixture(`"B=2", "A=2"`)), 0644); err != nil {
		t.Fatal(err)
	}
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "--replay-commands", trace)
	if code != 1 {
		t.Fatalf("changed env replay exit code = %d, want 1", code)
	}
	ends := eventsOfType(events, "cmd.end")
	if len(ends) == 0 || ends[0].Data["error"].(map[string]any)["kind"] != "replay" {
		t.Fatalf("changed env replay error mismatch: %#v", ends)
	}
}

func TestCommandReplayKeyIncludesStdinDigest(t *testing.T) {
	fixture := func(input string) string {
		return `//go:build task

package main

import (
    "os/exec"
    "strings"
)

// Default consumes stdin.
func Default() error {
    cmd := exec.Command("cat")
    cmd.Stdin = strings.NewReader("` + input + `")
    return cmd.Run()
}
`
	}
	dir := writeFixture(t, map[string]string{"Taskfile.go": fixture("one")})
	trace := filepath.Join(dir, "trace.jsonl")
	code, _ := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "--record-commands", trace)
	if code != 0 {
		t.Fatalf("record exit code = %d", code)
	}
	code, _ = runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "--replay-commands", trace)
	if code != 0 {
		t.Fatalf("stdin replay exit code = %d", code)
	}
	if err := os.WriteFile(filepath.Join(dir, "Taskfile.go"), []byte(fixture("two")), 0644); err != nil {
		t.Fatal(err)
	}
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "--replay-commands", trace)
	if code != 1 {
		t.Fatalf("changed stdin replay exit code = %d, want 1", code)
	}
	ends := eventsOfType(events, "cmd.end")
	if len(ends) == 0 || ends[0].Data["error"].(map[string]any)["kind"] != "replay" {
		t.Fatalf("changed stdin replay error mismatch: %#v", ends)
	}
}

func TestCommandReplayRejectsStreamingStdinBeforeExecution(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import (
    "io"
    "os"
    "os/exec"
)

// Default consumes streaming stdin.
func Default() error {
    r, w := io.Pipe()
    go func() {
        w.Write([]byte("streamin"))
        w.Close()
    }()
    cmd := exec.Command("cat")
    cmd.Stdin = r
    cmd.Stdout = os.Stdout
    err := cmd.Run()
    r.Close()
    return err
}
`,
	})
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("normal streaming execution exit code = %d", code)
	}
	stdoutEvents := eventsOfType(events, "cmd.stdout")
	if len(stdoutEvents) != 1 || stdoutEvents[0].Data["text"] != "streamin" {
		t.Fatalf("normal streaming stdout mismatch: %#v", stdoutEvents)
	}

	trace := filepath.Join(dir, "trace.jsonl")
	code, events = runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "--record-commands", trace)
	if code != 1 {
		t.Fatalf("streaming record exit code = %d, want 1", code)
	}
	ends := eventsOfType(events, "cmd.end")
	if len(ends) != 1 || ends[0].Data["error"].(map[string]any)["kind"] != "replay" {
		t.Fatalf("streaming record error mismatch: %#v", ends)
	}
	if got := len(eventsOfType(events, "cmd.stdout")); got != 0 {
		t.Fatalf("streaming command executed before replay-key failure: stdout events=%d", got)
	}
	traceBytes, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	if len(traceBytes) != 0 {
		t.Fatalf("unexecutable streaming command should not be recorded: %q", traceBytes)
	}
}

func TestCommandReplayStdinDigestUsesUnreadSeekableSuffix(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"input.txt": "prefix-filein",
		"Taskfile.go": `//go:build task

package main

import (
    "os"
    "os/exec"
)

// Default consumes the unread suffix of a seekable file.
func Default() error {
    f, err := os.Open("input.txt")
    if err != nil { return err }
    defer f.Close()
    if _, err := f.Seek(int64(len("prefix-")), 0); err != nil { return err }
    cmd := exec.Command("cat")
    cmd.Stdin = f
    cmd.Stdout = os.Stdout
    return cmd.Run()
}
`,
	})
	trace := filepath.Join(dir, "trace.jsonl")
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "--record-commands", trace)
	if code != 0 {
		t.Fatalf("seekable record exit code = %d", code)
	}
	stdoutEvents := eventsOfType(events, "cmd.stdout")
	if len(stdoutEvents) != 1 || stdoutEvents[0].Data["text"] != "filein" {
		t.Fatalf("seekable stdin was not rewound to the original offset: %#v", stdoutEvents)
	}
	traceBytes, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	var rec map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(traceBytes), &rec); err != nil {
		t.Fatal(err)
	}
	wantDigest := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("filein")))
	if rec["stdin_digest"] != wantDigest {
		t.Fatalf("stdin digest = %#v, want %s", rec["stdin_digest"], wantDigest)
	}
	code, events = runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "--replay-commands", trace)
	if code != 0 {
		t.Fatalf("seekable replay exit code = %d", code)
	}
	stdoutEvents = eventsOfType(events, "cmd.stdout")
	if len(stdoutEvents) != 1 || stdoutEvents[0].Data["text"] != "filein" {
		t.Fatalf("seekable replay stdout mismatch: %#v", stdoutEvents)
	}
}

func TestCommandReplayUsesOccurrenceForRepeatedCommands(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

// Default runs the same command twice.
func Default() error {
    first, err := task.Output("printf", "same")
    if err != nil { return err }
    second, err := task.Output("printf", "same")
    if err != nil { return err }
    task.Log("outputs", first, second)
    return nil
}
`,
	})
	trace := filepath.Join(dir, "trace.jsonl")
	code, _ := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "--record-commands", trace)
	if code != 0 {
		t.Fatalf("record exit code = %d", code)
	}
	traceBytes, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSpace(traceBytes), []byte("\n"))
	if len(lines) != 2 {
		t.Fatalf("trace entry count = %d, want 2", len(lines))
	}
	for i, want := range []string{"one", "two"} {
		var rec map[string]any
		if err := json.Unmarshal(lines[i], &rec); err != nil {
			t.Fatal(err)
		}
		rec["stdout"] = want
		updated, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		lines[i] = updated
	}
	if err := os.WriteFile(trace, append(bytes.Join(lines, []byte("\n")), '\n'), 0644); err != nil {
		t.Fatal(err)
	}
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "--replay-commands", trace)
	if code != 0 {
		t.Fatalf("occurrence replay exit code = %d", code)
	}
	logs := eventsOfType(events, "log")
	if len(logs) != 1 || logs[0].Data["message"] != "outputs one two" {
		t.Fatalf("occurrence outputs mismatch: %#v", logs)
	}
}

func TestCommandReplayParallelSameArgvUsesEnvIdentity(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import (
    "os/exec"

    "github.com/podhmo/zuru/task"
)

var aout, bout string

// RoleA runs the shared argv with ROLE=a.
func RoleA() error {
    cmd := exec.Command("sh", "-c", "printf \"$ROLE\"")
    cmd.Env = []string{"ROLE=a"}
    out, err := cmd.Output()
    aout = string(out)
    return err
}

// RoleB runs the shared argv with ROLE=b.
func RoleB() error {
    cmd := exec.Command("sh", "-c", "printf \"$ROLE\"")
    cmd.Env = []string{"ROLE=b"}
    out, err := cmd.Output()
    bout = string(out)
    return err
}

// Default runs same-argv roles in parallel.
func Default() error {
    task.Deps(RoleA, RoleB)
    task.Log("roles", aout, bout)
    return nil
}
`,
	})
	trace := filepath.Join(dir, "trace.jsonl")
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "--record-commands", trace)
	if code != 0 {
		t.Fatalf("record exit code = %d", code)
	}
	logs := eventsOfType(events, "log")
	if len(logs) != 1 || logs[0].Data["message"] != "roles a b" {
		t.Fatalf("record roles mismatch: %#v", logs)
	}
	for i := range 10 {
		code, events = runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "--replay-commands", trace)
		if code != 0 {
			t.Fatalf("replay %d exit code = %d", i, code)
		}
		logs = eventsOfType(events, "log")
		if len(logs) != 1 || logs[0].Data["message"] != "roles a b" {
			t.Fatalf("replay %d roles mismatch: %#v", i, logs)
		}
	}
}

func TestInitCreatesTaskfileAndRefusesOverwrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "Taskfile.go")
	code, events := runCLI(t, "init", "-f", path)
	if code != 0 {
		t.Fatalf("init exit code = %d: %#v", code, events)
	}
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"//go:build task", "func Default() error", "task.Deps(Lint, Build)", "task.F(Compile", "func Deploy(env string, replicas int, dryRun bool) error"} {
		if !strings.Contains(string(src), want) {
			t.Fatalf("generated Taskfile lacks %q:\n%s", want, src)
		}
	}
	results := eventsOfType(events, "init.result")
	if len(results) != 1 || results[0].Data["status"] != "created" {
		t.Fatalf("init events mismatch: %#v", results)
	}

	code, events = runCLI(t, "run", "-f", path)
	if code != 0 {
		t.Fatalf("generated Taskfile run exit code = %d: %#v", code, events)
	}

	code, events = runCLI(t, "init", "-f", path)
	if code != 2 {
		t.Fatalf("overwrite exit code = %d, want 2", code)
	}
	errs := eventsOfType(events, "error")
	if len(errs) != 1 || errs[0].Data["error"].(map[string]any)["kind"] != "usage" {
		t.Fatalf("overwrite error mismatch: %#v", errs)
	}
}

// A built zuru binary must not require the Go toolchain for host-bound
// execution. Run in a helper process because minigo memoizes toolchain
// discovery per process.
func TestRunWithoutGoToolchain(t *testing.T) {
	const marker = "ZURU_TEST_RUN_WITHOUT_GO"
	if os.Getenv(marker) == "1" {
		taskfile := os.Getenv(marker + "_TASKFILE")
		outDir := os.Getenv(marker + "_OUT")
		runToFile := func(name string, args ...string) {
			t.Helper()
			f, err := os.Create(filepath.Join(outDir, name))
			if err != nil {
				t.Fatal(err)
			}
			code := runMain(context.Background(), append(args, "-f", taskfile), f)
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			if code != 0 {
				t.Fatalf("%s exit code = %d", name, code)
			}
		}
		runToFile("list.jsonl", "list")
		runToFile("run.jsonl", "run")
		return
	}

	dir := t.TempDir()
	taskfile := filepath.Join(dir, "Taskfile.go")
	src := `//go:build task

package main

import (
    "fmt"
    "os"
    "github.com/podhmo/zuru/task"
)

// Default writes output through host-bound packages.
func Default() error {
    fmt.Println("fmt-ok")
    if err := os.MkdirAll("out", 0755); err != nil { return err }
    if err := os.WriteFile("out/marker", []byte("ok"), 0644); err != nil { return err }
    task.Log("done")
    return nil
}
`
	if err := os.WriteFile(taskfile, []byte(src), 0644); err != nil {
		t.Fatal(err)
	}
	emptyBin := filepath.Join(dir, "bin")
	if err := os.Mkdir(emptyBin, 0755); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestRunWithoutGoToolchain$")
	cmd.Env = append(os.Environ(),
		marker+"=1",
		marker+"_TASKFILE="+taskfile,
		marker+"_OUT="+dir,
		"PATH="+emptyBin,
		"GOROOT="+filepath.Join(dir, "missing-goroot"),
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("helper process: %v\n%s", err, output)
	}
	if _, err := os.Stat(filepath.Join(dir, "out", "marker")); err != nil {
		t.Fatalf("host-bound os effect missing: %v", err)
	}
	for _, name := range []string{"list.jsonl", "run.jsonl"} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		events := decodeEvents(t, b)
		end := eventsOfType(events, "run.end")
		if len(end) != 1 || end[0].Data["status"] != "ok" {
			t.Fatalf("%s run.end mismatch: %#v", name, events)
		}
		for _, ev := range eventsOfType(events, "load.package") {
			if _, hasErr := ev.Data["error"]; hasErr {
				t.Fatalf("%s has speculative host-internal load error: %#v", name, ev.Data)
			}
		}
	}
}

func TestDoctorWithoutGoCommandDegradesToolingChecks(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

// Default runs the task.
func Default() error { return nil }
`,
	})
	path := filepath.Join(dir, "Taskfile.go")
	t.Setenv("PATH", t.TempDir())

	code, events := runCLI(t, "doctor", "-f", path)
	if code != 0 {
		t.Fatalf("doctor exit code = %d: %#v", code, events)
	}
	checks := eventsOfType(events, "doctor.check")
	byName := map[string]testEvent{}
	for _, ev := range checks {
		byName[ev.Data["check"].(string)] = ev
	}
	if byName["go_toolchain"].Data["status"] != "warn" {
		t.Fatalf("go_toolchain check mismatch: %#v", checks)
	}
	if got := byName["named_file_smoke"].Data["message"]; got != "go test named-file smoke check skipped" {
		t.Fatalf("named_file_smoke message mismatch: %#v", checks)
	}
}

func TestDoctorReportsToolingGuidance(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "Taskfile.go")
	code, _ := runCLI(t, "init", "-f", path)
	if code != 0 {
		t.Fatalf("init exit code = %d", code)
	}
	code, events := runCLI(t, "doctor", "-f", path)
	if code != 0 {
		t.Fatalf("doctor exit code = %d: %#v", code, events)
	}
	checks := eventsOfType(events, "doctor.check")
	byName := map[string]testEvent{}
	for _, ev := range checks {
		byName[ev.Data["check"].(string)] = ev
	}
	if byName["taskfile"].Data["status"] != "ok" || byName["build_tag"].Data["status"] != "ok" {
		t.Fatalf("taskfile checks mismatch: %#v", checks)
	}
	if byName["module"].Data["status"] != "warn" || byName["zuru_dependency"].Data["status"] != "warn" {
		t.Fatalf("module guidance mismatch: %#v", checks)
	}
	if _, ok := byName["named_file_smoke"]; !ok {
		t.Fatalf("named file smoke check missing: %#v", checks)
	}
}

func TestShortHelpPointsToLongHelp(t *testing.T) {
	code, output := runCLIOutput(t, "help")
	if code != 0 {
		t.Fatalf("help exit code = %d", code)
	}
	if !strings.Contains(output, "use zuru help --long") {
		t.Fatalf("short help lacks long-help guidance:\n%s", output)
	}
	for _, omitted := range []string{"Execution model:", "Taskfile API quick reference:", "Version provenance:", "zuru --help", "zuru -h", "zuru --version"} {
		if strings.Contains(output, omitted) {
			t.Fatalf("short help contains unexpected text %q:\n%s", omitted, output)
		}
	}
}

func TestLongHelpDocumentsTraceAndCompositionContracts(t *testing.T) {
	code, output := runCLIOutput(t, "help", "--long")
	if code != 0 {
		t.Fatalf("help exit code = %d", code)
	}
	text := output
	if strings.HasPrefix(text, "{") || strings.Contains(text, `"type":"help"`) {
		t.Fatalf("help should be plain text, got:\n%s", text)
	}
	for _, want := range []string{
		"stdin and explicit env are stored only as digests",
		"non-rewindable streaming stdin is a strict replay error",
		"replayed commands are not executed; filesystem and other external side effects are not reproduced",
		"--rerun-failed is not replay: it executes the current Taskfile again, so side effects can recur",
		"dry-run returns empty task.Output output, so output-dependent branches can differ from real runs",
		"zuru run -f subdir/Taskfile.go",
		"nested event forwarding into the parent event stream is not guaranteed",
		"GOFLAGS=-tags=task",
		"go doc github.com/podhmo/zuru/task",
		"source-only standard-library imports need a readable GOROOT",
		"external module source needs local source or an existing module cache",
		"task.Output(name string, args ...string) (string, error); empty output in dry-run",
		"editor and go doc support need the module dependency",
		"zuru init creates a representative starter Taskfile",
		"the working directory is the Taskfile directory",
		"--quiet (-q) suppresses routine stdout events",
		"quiet and text-format run output are projections of the same full JSONL event stream",
		"run.end with run_record_path",
		"run_record_incomplete",
		"zuru run stores that stream in .zuru/runs/<run_id>.jsonl",
		"run records persist after successful runs and may contain command/script output verbatim",
		"zuru show reads a stored run record and writes selected original events",
		"with --task or --failed, show output is limited to matching spans",
		"zuru list is static discovery; zuru run is the execution check",
		"Taskfiles are trusted code",
		"[]string parameters require --task-json",
		"explicitly named files load even when build tags would exclude them",
		"zuru_revision, zuru_revision_time, and zuru_revision_dirty",
		"--format text or ZURU_REPORT_FORMAT=text",
		"Help output is always plain text",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("help lacks %q:\n%s", want, text)
		}
	}
}

func TestConventionalHelpAndVersionFlags(t *testing.T) {
	for _, arg := range []string{"--help", "-h"} {
		code, output := runCLIOutput(t, arg)
		if code != 0 {
			t.Fatalf("%s exit code = %d", arg, code)
		}
		if !strings.Contains(output, "Usage:") || strings.HasPrefix(output, "{") {
			t.Fatalf("%s should print plain help, got %q", arg, output)
		}
	}

	code, events := runCLI(t, "--version")
	if code != 0 {
		t.Fatalf("--version exit code = %d", code)
	}
	versions := eventsOfType(events, "version")
	if len(versions) != 1 || versions[0].Data["zuru"] == "" {
		t.Fatalf("version event mismatch: %#v", events)
	}
}

func TestTextOutputFormatRun(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import (
    "fmt"
    "github.com/podhmo/zuru/task"
)

// Default produces human-readable output.
func Default() error {
    fmt.Println("hello")
    task.Log("semantic fact")
    return task.Run("sh", "-c", "printf 'command output\\n'")
}
`,
	})
	code, output := runCLIOutput(t, "run", "--format=text", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("exit code = %d, output=%q", code, output)
	}
	for _, want := range []string{"==> Default\n", "hello\n", "semantic fact\n", "$ sh -c", "command output\n"} {
		if !strings.Contains(output, want) {
			t.Fatalf("text output lacks %q:\n%s", want, output)
		}
	}
	if strings.Contains(output, `"type"`) || strings.Contains(output, "run.start") {
		t.Fatalf("text output contains JSONL/event metadata:\n%s", output)
	}
}

func TestTextOutputFormatListFromEnvironment(t *testing.T) {
	t.Setenv("ZURU_REPORT_FORMAT", "text")
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

// Build builds it.
func Build() {}

// Deploy deploys it.
func Deploy(env string, replicas int) {}
`,
	})
	code, output := runCLIOutput(t, "list", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("exit code = %d, output=%q", code, output)
	}
	if !strings.Contains(output, "Build()  builds it.\n") || !strings.Contains(output, "Deploy(env string, replicas int)  deploys it.\n") {
		t.Fatalf("text list output mismatch:\n%s", output)
	}
}

func TestOutputFormatFlagBeforeCommand(t *testing.T) {
	code, output := runCLIOutput(t, "--format", "text", "version")
	if code != 0 {
		t.Fatalf("exit code = %d, output=%q", code, output)
	}
	if !strings.HasPrefix(output, "zuru ") || !strings.Contains(output, "\nminigo ") {
		t.Fatalf("text version output mismatch: %q", output)
	}
}

func TestExplicitJSONLOutputFormat(t *testing.T) {
	code, events := runCLI(t, "--format=jsonl", "version")
	if code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	if len(eventsOfType(events, "version")) != 1 {
		t.Fatalf("version events = %#v", events)
	}
}

func TestInvalidOutputFormatIsUsageErrorInJSONL(t *testing.T) {
	code, events := runCLI(t, "run", "--format=yaml")
	if code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	errs := eventsOfType(events, "error")
	if len(errs) != 1 {
		t.Fatalf("error events = %#v", errs)
	}
	errObj := errs[0].Data["error"].(map[string]any)
	if errObj["kind"] != "usage" || !strings.Contains(errObj["message"].(string), "format") {
		t.Fatalf("format error mismatch: %#v", errObj)
	}
}

func TestTextOutputFormatDoesNotDuplicateCommandError(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

// Fail runs a failing command.
func Fail() error { return task.Sh("echo out; exit 7") }
`,
	})
	code, output := runCLIOutput(t, "run", "--format=text", "-f", filepath.Join(dir, "Taskfile.go"), "Fail")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1; output=%q", code, output)
	}
	if got := strings.Count(output, "exit status 7"); got != 1 {
		t.Fatalf("command error occurrence count = %d, want 1:\n%s", got, output)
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

func runRecordPathFromTextOutput(t *testing.T, output string) string {
	t.Helper()
	const prefix = "run record: "
	_, after, ok := strings.Cut(output, prefix)
	if !ok {
		t.Fatalf("text output lacks run record path:\n%s", output)
	}
	path, _, _ := strings.Cut(after, "\n")
	return strings.TrimSpace(path)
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

func TestExplicitOutputFormatOverridesInvalidEnvironment(t *testing.T) {
	t.Setenv("ZURU_REPORT_FORMAT", "yaml")
	code, output := runCLIOutput(t, "--format", "text", "version")
	if code != 0 {
		t.Fatalf("exit code = %d, output=%q", code, output)
	}
	if !strings.HasPrefix(output, "zuru ") {
		t.Fatalf("text version output mismatch: %q", output)
	}
}

func TestInvalidEnvironmentOutputFormatIsUsageErrorInJSONL(t *testing.T) {
	t.Setenv("ZURU_REPORT_FORMAT", "yaml")
	code, events := runCLI(t, "version")
	if code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	errs := eventsOfType(events, "error")
	if len(errs) != 1 || !strings.Contains(errs[0].Data["error"].(map[string]any)["message"].(string), "ZURU_REPORT_FORMAT") {
		t.Fatalf("environment format error mismatch: %#v", events)
	}
}

func TestNoArgsUsageErrorPointsToHelp(t *testing.T) {
	code, events := runCLI(t)
	if code != 2 {
		t.Fatalf("no-args exit code = %d, want 2", code)
	}
	errs := eventsOfType(events, "error")
	if len(errs) != 1 {
		t.Fatalf("error events = %#v", errs)
	}
	errObj := errs[0].Data["error"].(map[string]any)
	if errObj["kind"] != "usage" || !strings.Contains(errObj["message"].(string), "zuru help") {
		t.Fatalf("no-args error mismatch: %#v", errObj)
	}
}

func TestResolveZuruVersion(t *testing.T) {
	for _, tc := range []struct {
		name          string
		stamped       string
		moduleVersion string
		want          string
	}{
		{name: "stamped release", stamped: "v0.2.0", moduleVersion: "v0.0.0-20261220000000-abcdefabcdef", want: "v0.2.0"},
		{name: "module install", stamped: "dev", moduleVersion: "v0.0.0-20261220000000-abcdefabcdef", want: "v0.0.0-20261220000000-abcdefabcdef"},
		{name: "local build", stamped: "dev", moduleVersion: "(devel)", want: "dev"},
		{name: "no build info", stamped: "dev", moduleVersion: "", want: "dev"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveZuruVersion(tc.stamped, tc.moduleVersion); got != tc.want {
				t.Fatalf("resolveZuruVersion() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestEffectTraceModeAndDefaultSuppression(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "os"

// Default writes and renames files.
func Default() error {
    if err := os.MkdirAll("nested", 0755); err != nil { return err }
    if err := os.WriteFile("nested/input.txt", []byte("x"), 0644); err != nil { return err }
    return os.Rename("nested/input.txt", "nested/output.txt")
}
`,
	})
	taskfile := filepath.Join(dir, "Taskfile.go")
	code, events := runCLI(t, "run", "-f", taskfile)
	if code != 0 {
		t.Fatalf("normal exit code = %d: %#v", code, events)
	}
	if _, err := os.Stat(filepath.Join(dir, "nested", "output.txt")); err != nil {
		t.Fatalf("normal mutation missing: %v", err)
	}
	if got := len(eventsOfType(events, "effect.start")); got != 0 {
		t.Fatalf("normal run emitted %d effect.start events", got)
	}

	if err := os.RemoveAll(filepath.Join(dir, "nested")); err != nil {
		t.Fatal(err)
	}
	code, events = runCLI(t, "run", "--trace-effects", "-f", taskfile)
	if code != 0 {
		t.Fatalf("trace exit code = %d: %#v", code, events)
	}
	starts := eventsOfType(events, "effect.start")
	ends := eventsOfType(events, "effect.end")
	if len(starts) != 3 || len(ends) != 3 {
		t.Fatalf("trace effect count mismatch: starts=%#v ends=%#v", starts, ends)
	}
	for _, ev := range append(starts, ends...) {
		if ev.Data["coverage"] != "selected-os-package-mutators" {
			t.Fatalf("coverage marker missing: %#v", ev)
		}
	}
	for _, ev := range ends {
		if ev.Data["status"] != "ok" {
			t.Fatalf("trace effect status mismatch: %#v", ends)
		}
	}
}

func TestDryRunReturnedHandleEffectIsUnsupported(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "os"

// Default creates a file handle.
func Default() error {
    f, err := os.Create("created.txt")
    if err != nil { return err }
    defer f.Close()
    _, err = f.WriteString("x")
    return err
}
`,
	})
	code, events := runCLI(t, "run", "--dry-run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 1 {
		t.Fatalf("dry-run exit code = %d, want 1", code)
	}
	if _, err := os.Stat(filepath.Join(dir, "created.txt")); !os.IsNotExist(err) {
		t.Fatalf("created.txt exists or stat failed: %v", err)
	}
	ends := eventsOfType(events, "effect.end")
	if len(ends) != 1 || ends[0].Data["status"] != "unsupported" {
		t.Fatalf("unsupported effect mismatch: %#v", ends)
	}
	errs := eventsOfType(events, "error")
	if len(errs) == 0 || errs[len(errs)-1].Data["error"].(map[string]any)["kind"] != "effect" {
		t.Fatalf("effect error kind mismatch: %#v", errs)
	}
}

func TestOpenFileReturnedHandleStillWorksWhenTraced(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import (
    "fmt"
    "os"
)

// Default writes through a returned handle.
func Default() error {
    f, err := os.OpenFile("handle.txt", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
    if err != nil { return err }
    defer f.Close()
    fmt.Println(f.Name())
    _, err = f.WriteString("x")
    return err
}
`,
	})
	code, events := runCLI(t, "run", "--trace-effects", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("exit code = %d: %#v", code, events)
	}
	data, err := os.ReadFile(filepath.Join(dir, "handle.txt"))
	if err != nil || string(data) != "x" {
		t.Fatalf("handle write mismatch: data=%q err=%v", data, err)
	}
	ends := eventsOfType(events, "effect.end")
	if len(ends) != 1 || ends[0].Data["status"] != "ok" {
		t.Fatalf("openfile effect mismatch: %#v", ends)
	}
	outputs := eventsOfType(events, "script.output")
	if len(outputs) != 1 || outputs[0].Data["text"] != "handle.txt\n" {
		t.Fatalf("file name output mismatch: %#v", outputs)
	}
}

func TestFailedOSEffectKeepsEffectErrorKind(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "os"

// Default returns a filesystem failure.
func Default() error {
    return os.Remove("missing.txt")
}
`,
	})
	code, events := runCLI(t, "run", "--trace-effects", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 1 {
		t.Fatalf("exit code = %d, want 1: %#v", code, events)
	}
	ends := eventsOfType(events, "effect.end")
	if len(ends) != 1 || ends[0].Data["status"] != "error" {
		t.Fatalf("effect end mismatch: %#v", ends)
	}
	errs := eventsOfType(events, "error")
	if len(errs) == 0 || errs[len(errs)-1].Data["error"].(map[string]any)["kind"] != "effect" {
		t.Fatalf("effect error kind mismatch: %#v", errs)
	}
}

func TestTruncateLargeSizeKeepsInt64Width(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "os"

// Default grows a sparse file beyond the uint32 range.
func Default() error {
    return os.Truncate("large.bin", 1<<32)
}
`,
	})
	if err := os.WriteFile(filepath.Join(dir, "large.bin"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("exit code = %d: %#v", code, events)
	}
	st, err := os.Stat(filepath.Join(dir, "large.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if st.Size() != 1<<32 {
		t.Fatalf("large.bin size = %d, want %d", st.Size(), int64(1<<32))
	}
}

func TestTruncateAbsolutePathDoesNotCleanSymlinkDotdot(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "os"

// Default passes an absolute path whose .. follows a symlink.
func Default() error {
    cwd, err := os.Getwd()
    if err != nil { return err }
    return os.Truncate(cwd+"/link/../target", 0)
}
`,
	})
	if err := os.MkdirAll(filepath.Join(dir, "realdir", "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("realdir", "sub"), filepath.Join(dir, "link")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "realdir", "target"), []byte("truncated"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "target"), []byte("decoy"), 0644); err != nil {
		t.Fatal(err)
	}
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("exit code = %d: %#v", code, events)
	}
	content, err := os.ReadFile(filepath.Join(dir, "realdir", "target"))
	if err != nil {
		t.Fatal(err)
	}
	if len(content) != 0 {
		t.Fatalf("realdir/target content = %q, want empty", content)
	}
	content, err = os.ReadFile(filepath.Join(dir, "target"))
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "decoy" {
		t.Fatalf("lexically cleaned target content = %q, want decoy", content)
	}
}

func TestTruncateTrailingSeparatorDoesNotTruncateRegularFile(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "os"

// Default passes a trailing separator after a regular file name.
func Default() error {
    return os.Truncate("output.log/", 0)
}
`,
	})
	if err := os.WriteFile(filepath.Join(dir, "output.log"), []byte("keep"), 0644); err != nil {
		t.Fatal(err)
	}
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 1 {
		t.Fatalf("exit code = %d, want 1: %#v", code, events)
	}
	content, err := os.ReadFile(filepath.Join(dir, "output.log"))
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "keep" {
		t.Fatalf("output.log content = %q, want keep", content)
	}
}

func TestTruncateAcceptsIntegerValuedExponentConstant(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "os"

// Default uses an exponent constant that Go can represent as int64.
func Default() error {
    return os.Truncate("output.log", 1e6)
}
`,
	})
	if err := os.WriteFile(filepath.Join(dir, "output.log"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("exit code = %d: %#v", code, events)
	}
	st, err := os.Stat(filepath.Join(dir, "output.log"))
	if err != nil {
		t.Fatal(err)
	}
	if st.Size() != int64(1e6) {
		t.Fatalf("output.log size = %d, want %d", st.Size(), int64(1e6))
	}
}

func TestOSChdirIsUnsupported(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "os"

// Default tries to leave the Taskfile directory.
func Default() error {
    if err := os.Mkdir("nested", 0755); err != nil { return err }
    if err := os.Chdir("nested"); err != nil { return err }
    return os.WriteFile("inside.txt", []byte("x"), 0644)
}
`,
	})
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	code, events := runCLI(t, "run", "--trace-effects", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 1 {
		t.Fatalf("exit code = %d, want 1: %#v", code, events)
	}
	if got, err := os.Getwd(); err != nil || got != cwd {
		t.Fatalf("host cwd changed: got=%q err=%v want=%q", got, err, cwd)
	}
	if _, err := os.Stat(filepath.Join(dir, "nested", "inside.txt")); !os.IsNotExist(err) {
		t.Fatalf("inside.txt exists or stat failed: %v", err)
	}
	ends := eventsOfType(events, "effect.end")
	if len(ends) != 2 || ends[1].Data["status"] != "unsupported" {
		t.Fatalf("chdir effect mismatch: %#v", ends)
	}
	errs := eventsOfType(events, "error")
	if len(errs) == 0 || errs[len(errs)-1].Data["error"].(map[string]any)["kind"] != "effect" {
		t.Fatalf("effect error kind mismatch: %#v", errs)
	}
}

func TestDryRunSelectedOSEffectCoverageList(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "os"

// Default touches every selected package-level mutator.
func Default() error {
    _ = os.Chmod("x", 0644)
    _, _ = os.Create("create")
    _, _ = os.CreateTemp("tmp", "create-*")
    _ = os.Link("old", "new")
    _ = os.Mkdir("dir", 0755)
    _ = os.MkdirAll("dir/all", 0755)
    _, _ = os.MkdirTemp("tmp", "dir-*")
    _, _ = os.OpenFile("open", os.O_CREATE|os.O_WRONLY, 0644)
    _ = os.Remove("remove")
    _ = os.RemoveAll("remove-all")
    _ = os.Rename("before", "after")
    _ = os.Symlink("target", "link")
    _ = os.Truncate("truncate", 1)
    _ = os.WriteFile("write", []byte("x"), 0644)
    _ = os.Chdir("dir")
    os.Clearenv()
    _ = os.Setenv("A", "1")
    _ = os.Unsetenv("A")
    return nil
}
`,
	})
	code, events := runCLI(t, "run", "--dry-run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("exit code = %d: %#v", code, events)
	}
	ends := eventsOfType(events, "effect.end")
	got := map[string]string{}
	for _, ev := range ends {
		startOp := ""
		for _, start := range eventsOfType(events, "effect.start") {
			if start.SpanID == ev.SpanID {
				startOp = start.Data["op"].(string)
			}
		}
		got[startOp] = ev.Data["status"].(string)
	}
	want := map[string]string{
		"chmod": "skipped", "create": "unsupported", "createtemp": "unsupported", "link": "skipped",
		"mkdir": "skipped", "mkdirall": "skipped", "mkdirtemp": "unsupported", "openfile": "unsupported",
		"remove": "skipped", "removeall": "skipped", "rename": "skipped", "symlink": "skipped",
		"truncate": "skipped", "writefile": "skipped", "chdir": "unsupported", "clearenv": "skipped",
		"setenv": "skipped", "unsetenv": "skipped",
	}
	if len(got) != len(want) {
		t.Fatalf("effect coverage count = %d, want %d: %#v", len(got), len(want), got)
	}
	for op, status := range want {
		if got[op] != status {
			t.Fatalf("effect %s status = %q, want %q: %#v", op, got[op], status, got)
		}
	}
}

func TestLoadTraceClassificationAndDeclaredClosure(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import (
    "fmt"
    "os"
    "fixture.test/zuru-cli/subpkg"
)

// Default uses host-bound and user-source imports.
func Default() {
    fmt.Println(subpkg.Value())
    _ = os.Getenv("ZURU_TEST")
}
`,
		"subpkg/sub.go": `package subpkg

import "fixture.test/zuru-cli/transitive"

func Value() string { return transitive.Value() }
`,
		"transitive/transitive.go": `package transitive

func Value() string { return "ok" }
`,
	})
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("exit code = %d: %#v", code, events)
	}
	entries := eventsOfType(events, "load.entry")
	if len(entries) != 1 {
		t.Fatalf("load.entry count = %d", len(entries))
	}
	closure, ok := entries[0].Data["declared_import_closure"].([]any)
	if !ok || len(closure) == 0 {
		t.Fatalf("declared closure missing: %#v", entries[0].Data)
	}
	closureByPath := map[string]string{}
	for _, item := range closure {
		obj := item.(map[string]any)
		closureByPath[obj["path"].(string)] = obj["resolution"].(string)
		if obj["best_effort"] != true {
			t.Fatalf("closure entry lacks best_effort: %#v", obj)
		}
	}
	for path, want := range map[string]string{
		"fmt":                              "host-bound",
		"os":                               "host-bound",
		"fixture.test/zuru-cli/subpkg":     "user-source",
		"fixture.test/zuru-cli/transitive": "user-source",
	} {
		if closureByPath[path] != want {
			t.Fatalf("closure %s = %q, want %q: %#v", path, closureByPath[path], want, closureByPath)
		}
	}
	origins := map[string]string{}
	for _, ev := range eventsOfType(events, "load.package") {
		if path, ok := ev.Data["requested_import_path"].(string); ok {
			origins[path] = ev.Data["origin"].(string)
		}
	}
	if origins["fixture.test/zuru-cli/subpkg"] != "user-source" || origins["fixture.test/zuru-cli/transitive"] != "user-source" {
		t.Fatalf("user source origins mismatch: %#v", origins)
	}
	if origins["io/fs"] != "host-internal" {
		t.Fatalf("io/fs origin = %q, want host-internal: %#v", origins["io/fs"], origins)
	}
}

func TestLoadTraceSharedDirectImportIsAmbiguous(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import (
    "io/fs"
    "os"
)

// Default directly uses a package also materialized through host internals.
func Default() {
    _ = fs.ValidPath("x")
    _ = os.Getenv("ZURU_TEST")
}
`,
	})
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("exit code = %d: %#v", code, events)
	}
	found := ""
	for _, ev := range eventsOfType(events, "load.package") {
		if ev.Data["requested_import_path"] == "io/fs" {
			found = ev.Data["origin"].(string)
		}
	}
	if found != "ambiguous" {
		t.Fatalf("io/fs origin = %q, want ambiguous", found)
	}
}
