package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
