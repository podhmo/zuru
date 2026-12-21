package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
