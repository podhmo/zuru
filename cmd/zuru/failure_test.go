package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	zuruevents "github.com/podhmo/zuru/internal/events"
)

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

func TestFailureDigestLineTruncationIsByteBoundedAndUTF8Safe(t *testing.T) {
	longASCII := strings.Repeat("a", failureDigestLineBytes+100)
	truncated := truncateFailureDigestLine(longASCII)
	if !strings.HasSuffix(truncated, failureDigestTruncationMark) {
		t.Fatalf("truncated line lacks marker: %q", truncated[len(truncated)-32:])
	}
	if got := len(strings.TrimSuffix(truncated, failureDigestTruncationMark)); got != failureDigestLineBytes {
		t.Fatalf("ASCII truncated payload bytes = %d, want %d", got, failureDigestLineBytes)
	}

	multibyte := strings.Repeat("a", failureDigestLineBytes-1) + "é" + strings.Repeat("b", 100)
	truncated = truncateFailureDigestLine(multibyte)
	payload := strings.TrimSuffix(truncated, failureDigestTruncationMark)
	if !utf8.ValidString(payload) {
		t.Fatalf("truncated payload is invalid UTF-8: %q", payload[len(payload)-16:])
	}
	if len(payload) >= failureDigestLineBytes {
		t.Fatalf("multibyte truncated payload bytes = %d, want less than %d", len(payload), failureDigestLineBytes)
	}
}

func TestFailureDigestCollectorCapsSerializedDigestBytes(t *testing.T) {
	collector := newFailureDigestCollector()
	const failureCount = 300
	for i := 0; i < failureCount; i++ {
		spanID := "s" + strconv.Itoa(i+1)
		line, err := json.Marshal(map[string]any{
			"type":    "task.end",
			"span_id": spanID,
			"task":    "Fail",
			"data":    map[string]any{"status": "error"},
		})
		if err != nil {
			t.Fatal(err)
		}
		collector.observe(append(line, '\n'))
	}

	digest := collector.digest()
	if len(digest.entries) == 0 || len(digest.entries) >= failureCount {
		t.Fatalf("digest entry count = %d, want a positive truncated count below %d", len(digest.entries), failureCount)
	}
	if digest.omittedEntries != failureCount-len(digest.entries) {
		t.Fatalf("omitted entries = %d, want %d", digest.omittedEntries, failureCount-len(digest.entries))
	}
	encoded, err := json.Marshal(digest.entries)
	if err != nil {
		t.Fatal(err)
	}
	if len(encoded) > failureDigestMaxBytes {
		t.Fatalf("serialized failure digest bytes = %d, want at most %d", len(encoded), failureDigestMaxBytes)
	}
}

func TestFailureDigestCollectorOmitsFirstEntryWhenItExceedsDigestBudget(t *testing.T) {
	collector := newFailureDigestCollector()
	line := strings.Repeat("\x00", failureDigestLineBytes)
	for i := 0; i < failureDigestStderrLines; i++ {
		eventLine, err := json.Marshal(map[string]any{
			"type":    "cmd.stderr",
			"span_id": "s1",
			"data":    map[string]any{"text": line},
		})
		if err != nil {
			t.Fatal(err)
		}
		collector.observe(append(eventLine, '\n'))
	}
	endLine, err := json.Marshal(map[string]any{
		"type":    "cmd.end",
		"span_id": "s1",
		"data":    map[string]any{"status": "error"},
	})
	if err != nil {
		t.Fatal(err)
	}
	collector.observe(append(endLine, '\n'))

	digest := collector.digest()
	if len(digest.entries) != 0 {
		t.Fatalf("digest entries = %d, want first oversized entry omitted", len(digest.entries))
	}
	if digest.omittedEntries != 1 {
		t.Fatalf("omitted entries = %d, want 1", digest.omittedEntries)
	}
	encoded, err := json.Marshal(digest.entries)
	if err != nil {
		t.Fatal(err)
	}
	if len(encoded) > failureDigestMaxBytes {
		t.Fatalf("serialized failure digest bytes = %d, want at most %d", len(encoded), failureDigestMaxBytes)
	}
}

func TestRunEndIncludesFailureDigestOmitted(t *testing.T) {
	var buf bytes.Buffer
	emitter := zuruevents.NewEmitter(&buf)
	digest := failureDigestResult{
		entries: []map[string]any{{
			"type":        "task",
			"span_id":     "s1",
			"task":        "Fail",
			"stderr_tail": []string{},
		}},
		omittedEntries: 2,
	}
	code := emitRunEndWithArtifacts(emitter, time.Now(), "error", 1, 1, 0, 0, digest, "", false, nil)
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	events := decodeEvents(t, buf.Bytes())
	end := eventsOfType(events, "run.end")[0]
	if end.Data["failure_digest_omitted"] != float64(2) {
		t.Fatalf("failure_digest_omitted mismatch: %#v", end.Data)
	}

	buf.Reset()
	code = emitRunEndWithArtifacts(emitter, time.Now(), "error", 1, 1, 0, 0, failureDigestResult{entries: []map[string]any{}, omittedEntries: 1}, "", false, nil)
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	end = decodeEvents(t, buf.Bytes())[0]
	digestValue, ok := end.Data["failure_digest"].([]any)
	if !ok || len(digestValue) != 0 {
		t.Fatalf("all-omitted failure digest should be an empty array: %#v", end.Data)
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

func TestUsageErrorIsJSONL(t *testing.T) {
	code, events := runCLI(t, "run", "--unknown")
	if code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if len(eventsOfType(events, "error")) == 0 || eventsOfType(events, "run.end")[0].Data["exit_code"] != float64(2) {
		t.Fatalf("usage events mismatch: %#v", events)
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
