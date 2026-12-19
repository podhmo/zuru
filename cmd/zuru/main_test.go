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
