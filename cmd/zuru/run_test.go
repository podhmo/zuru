package main

import (
	"path/filepath"
	"strings"
	"testing"
)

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
