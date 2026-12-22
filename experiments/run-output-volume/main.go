package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	tiktoken "github.com/pkoukk/tiktoken-go"
)

type measurement struct {
	Case    string `json:"case"`
	Surface string `json:"surface"`
	Bytes   int    `json:"bytes"`
	Tokens  int    `json:"tokens"`
}

type event struct {
	Type         string         `json:"type"`
	SpanID       string         `json:"span_id"`
	ParentSpanID string         `json:"parent_span_id"`
	Task         string         `json:"task"`
	Data         map[string]any `json:"data"`
	Raw          []byte         `json:"-"`
}

type scenario struct {
	name     string
	task     string
	taskfile string
	wantCode int
}

const successTaskfile = `//go:build task

package main

import "github.com/podhmo/zuru/task"

// Default runs a small parallel fanout.
func Default() error {
	task.Deps(
		task.F(Work, "api"),
		task.F(Work, "worker"),
		task.F(Work, "batch"),
	)
	task.Log("fanout complete")
	return nil
}

// Work is a parameterized dependency task.
func Work(name string) error {
	task.Log("work started", name)
	if err := task.Sh("sleep 0.1"); err != nil {
		return err
	}
	task.Log("work finished", name)
	return nil
}
`

const commandFailureTaskfile = `//go:build task

package main

import "github.com/podhmo/zuru/task"

// FailCommand intentionally returns a failing subprocess for diagnostics.
func FailCommand() error {
	return task.Sh("printf 'shell stdout\\n'; printf 'intentional command failure\\n' >&2; exit 7")
}
`

const noisyDependencyFailureTaskfile = `//go:build task

package main

import (
	"fmt"

	"github.com/podhmo/zuru/task"
)

// Default runs noisy siblings before one dependency fails.
func Default() error {
	task.Deps(Noisy, Failing)
	return nil
}

// Noisy writes ordinary script output.
func Noisy() error {
	for i := 0; i < 80; i++ {
		fmt.Printf("noise line %03d\n", i)
	}
	return nil
}

// Failing writes stderr detail and exits nonzero.
func Failing() error {
	return task.Sh("for i in $(seq 1 40); do printf 'failure detail %02d\\n' \"$i\" >&2; done; exit 7")
}
`

const largeStderrFailureTaskfile = `//go:build task

package main

import "github.com/podhmo/zuru/task"

// FailLarge writes many stderr lines before failing.
func FailLarge() error {
	return task.Sh("for i in $(seq 1 300); do printf 'large stderr line %03d\\n' \"$i\" >&2; done; exit 7")
}
`

const longLineFailureTaskfile = `//go:build task

package main

import "github.com/podhmo/zuru/task"

// FailLongLine writes one very long stderr line before failing.
func FailLongLine() error {
	return task.Sh("for i in $(seq 1 80); do printf '0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef' >&2; done; printf '\\n' >&2; exit 7")
}
`

func manyFailuresTaskfile(count int) string {
	var out strings.Builder
	out.WriteString(`//go:build task

package main

import "github.com/podhmo/zuru/task"

// Default runs many failing dependencies.
func Default() error {
	task.Deps(
`)
	for i := 0; i < count; i++ {
		fmt.Fprintf(&out, "\t\ttask.F(Fail%02d),\n", i)
	}
	out.WriteString(`	)
	return nil
}
`)
	for i := 0; i < count; i++ {
		fmt.Fprintf(&out, `
// Fail%02d is one independent failing dependency.
func Fail%02d() error {
	return task.Sh("printf 'failure %02d detail 1\\nfailure %02d detail 2\\n' >&2; exit 7")
}
`, i, i, i, i)
	}
	return out.String()
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	zuru := "zuru"
	if len(os.Args) > 1 {
		zuru = os.Args[1]
	}
	if strings.ContainsAny(zuru, `/\`) {
		abs, err := filepath.Abs(zuru)
		if err != nil {
			return err
		}
		zuru = abs
	}
	encoding, err := tiktoken.GetEncoding("cl100k_base")
	if err != nil {
		return err
	}
	scenarios := []scenario{
		{name: "success-fanout", task: "Default", taskfile: successTaskfile, wantCode: 0},
		{name: "command-failure", task: "FailCommand", taskfile: commandFailureTaskfile, wantCode: 1},
		{name: "noisy-dependency-failure", task: "Default", taskfile: noisyDependencyFailureTaskfile, wantCode: 1},
		{name: "large-stderr-failure", task: "FailLarge", taskfile: largeStderrFailureTaskfile, wantCode: 1},
		{name: "long-line-failure", task: "FailLongLine", taskfile: longLineFailureTaskfile, wantCode: 1},
		{name: "many-failures", task: "Default", taskfile: manyFailuresTaskfile(48), wantCode: 1},
	}
	var out []measurement
	for _, sc := range scenarios {
		measurements, err := measureScenario(zuru, sc, encoding)
		if err != nil {
			return fmt.Errorf("%s: %w", sc.name, err)
		}
		out = append(out, measurements...)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}

func measureScenario(zuru string, sc scenario, encoding *tiktoken.Tiktoken) ([]measurement, error) {
	dir, err := os.MkdirTemp("", "zuru-output-volume-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	taskfile := filepath.Join(dir, "Taskfile.go")
	if err := os.WriteFile(taskfile, []byte(sc.taskfile), 0644); err != nil {
		return nil, err
	}

	stdout, stderr, code, err := runCommand(dir, zuru, "--format=jsonl", "run", "-f", taskfile, sc.task)
	if err != nil {
		return nil, err
	}
	if code != sc.wantCode {
		return nil, fmt.Errorf("run exit code = %d, want %d: stderr=%s stdout=%s", code, sc.wantCode, stderr, stdout)
	}
	events, err := decodeEvents(stdout)
	if err != nil {
		return nil, err
	}
	recordPath := ""
	var summary bytes.Buffer
	var digestSummary []byte
	for _, ev := range events {
		if ev.Type != "run.end" {
			continue
		}
		path, _ := ev.Data["run_record_path"].(string)
		recordPath = path
		summary.Write(ev.Raw)
		summary.WriteByte('\n')
		digestData := map[string]any{}
		if digest, ok := ev.Data["failure_digest"]; ok {
			digestData["failure_digest"] = digest
		}
		if omitted, ok := ev.Data["failure_digest_omitted"]; ok {
			digestData["failure_digest_omitted"] = omitted
		}
		if len(digestData) != 0 {
			digestSummary, err = json.Marshal(digestData)
			if err != nil {
				return nil, err
			}
		}
	}
	if recordPath == "" {
		return nil, fmt.Errorf("run.end lacks run_record_path")
	}
	record, err := os.ReadFile(recordPath)
	if err != nil {
		return nil, err
	}
	recordEvents, err := decodeEvents(record)
	if err != nil {
		return nil, err
	}
	leafSelection := failureLeafAncestorSelection(recordEvents)
	if sc.wantCode != 0 {
		if len(leafSelection) == 0 {
			return nil, fmt.Errorf("%s failure leaf selection is empty", sc.name)
		}
		if sc.name == "noisy-dependency-failure" {
			text := string(leafSelection)
			if !strings.Contains(text, "failure detail") {
				return nil, fmt.Errorf("%s failure leaf selection lacks failure detail", sc.name)
			}
			if strings.Contains(text, "noise line") {
				return nil, fmt.Errorf("%s failure leaf selection contains successful sibling noise", sc.name)
			}
		}
	}

	showStdout, showStderr, showCode, err := runCommand(dir, zuru, "--format=jsonl", "show", "-f", taskfile, "last", "--failed")
	if err != nil {
		return nil, err
	}
	if showCode != 0 {
		return nil, fmt.Errorf("show exit code = %d: stderr=%s stdout=%s", showCode, showStderr, showStdout)
	}
	if sc.wantCode != 0 && len(showStdout) == 0 {
		return nil, fmt.Errorf("show --failed produced no output for failing scenario %s", sc.name)
	}

	quietStdout, quietStderr, quietCode, err := runCommand(dir, zuru, "--format=jsonl", "run", "-f", taskfile, "--quiet", sc.task)
	if err != nil {
		return nil, err
	}
	if quietCode != sc.wantCode {
		return nil, fmt.Errorf("quiet run exit code = %d, want %d: stderr=%s stdout=%s", quietCode, sc.wantCode, quietStderr, quietStdout)
	}

	return []measurement{
		measure(sc.name, "full-jsonl-record", record, encoding),
		measure(sc.name, "terminal-run-end-summary", summary.Bytes(), encoding),
		measure(sc.name, "failure-digest", digestSummary, encoding),
		measure(sc.name, "show-failed", showStdout, encoding),
		measure(sc.name, "failure-leaf-ancestor-selection", leafSelection, encoding),
		measure(sc.name, "quiet-failure-output", quietStdout, encoding),
	}, nil
}

func failureLeafAncestorSelection(events []event) []byte {
	parentBySpan := map[string]string{}
	failedSpans := map[string]bool{}
	for _, ev := range events {
		if ev.SpanID != "" && ev.ParentSpanID != "" {
			parentBySpan[ev.SpanID] = ev.ParentSpanID
		}
		if (ev.Type == "task.end" || ev.Type == "cmd.end") && ev.Data["status"] == "error" && ev.SpanID != "" {
			failedSpans[ev.SpanID] = true
		}
	}
	if len(failedSpans) == 0 {
		return nil
	}

	hasFailedDescendant := func(root string) bool {
		for candidate := range failedSpans {
			if candidate == root {
				continue
			}
			for parent := parentBySpan[candidate]; parent != ""; parent = parentBySpan[parent] {
				if parent == root {
					return true
				}
			}
		}
		return false
	}
	failedLeaves := map[string]bool{}
	for span := range failedSpans {
		if !hasFailedDescendant(span) {
			failedLeaves[span] = true
		}
	}

	children := map[string][]string{}
	for span, parent := range parentBySpan {
		children[parent] = append(children[parent], span)
	}
	leafSubtrees := map[string]bool{}
	stack := make([]string, 0, len(failedLeaves))
	for span := range failedLeaves {
		stack = append(stack, span)
	}
	for len(stack) != 0 {
		span := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if leafSubtrees[span] {
			continue
		}
		leafSubtrees[span] = true
		stack = append(stack, children[span]...)
	}

	ancestorIdentitySpans := map[string]bool{}
	for leaf := range failedLeaves {
		for parent := parentBySpan[leaf]; parent != ""; parent = parentBySpan[parent] {
			ancestorIdentitySpans[parent] = true
		}
	}

	var out bytes.Buffer
	for _, ev := range events {
		include := leafSubtrees[ev.SpanID] || leafSubtrees[ev.ParentSpanID]
		if !include && ancestorIdentitySpans[ev.SpanID] && (ev.Type == "task.start" || ev.Type == "task.end") {
			include = true
		}
		if include {
			out.Write(ev.Raw)
			out.WriteByte('\n')
		}
	}
	return out.Bytes()
}

func measure(caseName, surface string, data []byte, encoding *tiktoken.Tiktoken) measurement {
	return measurement{
		Case:    caseName,
		Surface: surface,
		Bytes:   len(data),
		Tokens:  len(encoding.Encode(string(data), nil, nil)),
	}
}

func runCommand(dir, name string, args ...string) ([]byte, []byte, int, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return stdout.Bytes(), stderr.Bytes(), 0, nil
	}
	if exit, ok := err.(*exec.ExitError); ok {
		return stdout.Bytes(), stderr.Bytes(), exit.ExitCode(), nil
	}
	return stdout.Bytes(), stderr.Bytes(), -1, err
}

func decodeEvents(data []byte) ([]event, error) {
	var out []event
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var ev event
		if err := json.Unmarshal(line, &ev); err != nil {
			return nil, fmt.Errorf("decode event %q: %w", strings.TrimSpace(string(line)), err)
		}
		ev.Raw = append([]byte(nil), line...)
		out = append(out, ev)
	}
	return out, nil
}
