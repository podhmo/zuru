package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
)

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

func TestQuietUsageErrorStaysQuiet(t *testing.T) {
	code, events := runCLI(t, "run", "--quiet", "--unknown")
	if code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if len(events) != 2 || events[0].Type != "error" || events[1].Type != "run.end" {
		t.Fatalf("quiet usage event types mismatch: %#v", events)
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
