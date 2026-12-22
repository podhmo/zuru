package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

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

	code, rerunEvents := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "--rerun-failed", "last")
	if code != 0 {
		t.Fatalf("rerun cancelled record exit code = %d: %#v", code, rerunEvents)
	}
	if got := len(eventsOfType(rerunEvents, "task.start")); got != 0 {
		t.Fatalf("cancelled task should not be rerun: %#v", eventsOfType(rerunEvents, "task.start"))
	}
}
