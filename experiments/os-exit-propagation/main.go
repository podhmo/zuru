package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type event struct {
	Type string         `json:"type"`
	Task string         `json:"task"`
	Data map[string]any `json:"data"`
}

type summary struct {
	Scenario         string   `json:"scenario"`
	CLIArgs          []string `json:"cli_args"`
	ExitCode         int      `json:"exit_code"`
	DurationMS       int64    `json:"duration_ms"`
	RunEndStatus     string   `json:"run_end_status"`
	RunEndExitCode   int      `json:"run_end_exit_code"`
	TaskEnds         []string `json:"task_ends"`
	RunErrors        []string `json:"run_errors"`
	RequestedExits   []int    `json:"requested_exit_codes"`
	CommandEnds      []string `json:"command_ends"`
	ScriptOutput     []string `json:"script_output"`
	Markers          []string `json:"markers"`
	MissingTaskEnd   []string `json:"missing_task_end"`
	TaskErrorDetails []string `json:"task_error_details"`
}

type scenario struct {
	name  string
	src   string
	tasks []string
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	repo, err := filepath.Abs("../..")
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "zuru-os-exit-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	bin := filepath.Join(tmp, "zuru")
	build := exec.Command("go", "build", "-o", bin, "./cmd/zuru")
	build.Dir = repo
	if out, err := build.CombinedOutput(); err != nil {
		return fmt.Errorf("build zuru: %w\n%s", err, out)
	}

	scenarios := []scenario{
		{name: "direct-exit7", src: directExitSource(7)},
		{name: "direct-exit0", src: directExitSource(0)},
		{name: "sequence-exit0", src: sequenceSource(0), tasks: []string{"First", "Second"}},
		{name: "sequence-exit7", src: sequenceSource(7), tasks: []string{"First", "Second"}},
		{name: "dependency-exit7", src: dependencyExitSource(7)},
		{name: "dependency-exit0", src: dependencyExitSource(0)},
		{name: "dependency-exit0-reversed", src: strings.Replace(dependencyExitSource(0), "task.Deps(ExitDep, SlowDep)", "task.Deps(SlowDep, ExitDep)", 1)},
		{name: "init-exit5", src: initExitSource(5)},
	}

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	for _, sc := range scenarios {
		fixture := filepath.Join(tmp, sc.name)
		if err := writeFixture(fixture, sc.src); err != nil {
			return err
		}
		got, err := observe(bin, sc, fixture)
		if err != nil {
			return err
		}
		if err := enc.Encode(got); err != nil {
			return err
		}
	}
	return nil
}

func directExitSource(code int) string {
	return fmt.Sprintf(`//go:build task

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
`, code)
}

func sequenceSource(code int) string {
	return fmt.Sprintf(`//go:build task

package main

import (
    "fmt"
    "os"
)

// First exits before returning.
func First() {
    fmt.Println("first-before")
    defer fmt.Println("first-defer")
    os.Exit(%d)
    fmt.Println("first-after")
}

// Second records whether the next explicit task starts.
func Second() { fmt.Println("second-ran") }
`, code)
}

func dependencyExitSource(code int) string {
	return fmt.Sprintf(`//go:build task

package main

import (
    "fmt"
    "os"
    "time"

    "github.com/podhmo/zuru/task"
)

// ExitDep exits while a sibling dependency is active.
func ExitDep() {
    fmt.Println("exitdep-before")
    time.Sleep(50 * time.Millisecond)
    os.Exit(%d)
}

// SlowDep keeps a host subprocess active.
func SlowDep() error {
    err := task.Run("sleep", "0.35")
    fmt.Println("slow-after-command")
    return err
}

// Default runs the exiting and slow dependencies in parallel.
func Default() error {
    task.Deps(ExitDep, SlowDep)
    fmt.Println("default-after-deps")
    return nil
}
`, code)
}

func initExitSource(code int) string {
	return fmt.Sprintf(`//go:build task

package main

import (
    "fmt"
    "os"
)

func init() { os.Exit(%d) }

// Default records whether task execution starts.
func Default() { fmt.Println("default-ran") }
`, code)
}

func writeFixture(dir, taskfile string) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	files := map[string]string{
		"go.mod":      "module fixture.test/os-exit\n\ngo 1.27.0\n",
		"Taskfile.go": taskfile,
	}
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0644); err != nil {
			return err
		}
	}
	return nil
}

func observe(bin string, sc scenario, fixture string) (summary, error) {
	args := []string{"run", "-f", filepath.Join(fixture, "Taskfile.go")}
	args = append(args, sc.tasks...)
	cmd := exec.Command(bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	start := time.Now()
	err := cmd.Run()
	duration := time.Since(start)
	exitCode := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		} else {
			return summary{}, fmt.Errorf("%s: start zuru: %w", sc.name, err)
		}
	}

	var events []event
	for _, line := range bytes.Split(bytes.TrimSpace(stdout.Bytes()), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var ev event
		if err := json.Unmarshal(line, &ev); err != nil {
			return summary{}, fmt.Errorf("%s: decode %q: %w\nstderr:\n%s", sc.name, line, err, stderr.String())
		}
		events = append(events, ev)
	}

	out := summary{Scenario: sc.name, CLIArgs: sc.tasks, ExitCode: exitCode, DurationMS: duration.Milliseconds()}
	started := map[string]bool{}
	ended := map[string]bool{}
	for _, ev := range events {
		switch ev.Type {
		case "run.end":
			out.RunEndStatus, _ = ev.Data["status"].(string)
			out.RunEndExitCode = int(ev.Data["exit_code"].(float64))
		case "task.start":
			started[ev.Task] = true
		case "task.end":
			ended[ev.Task] = true
			status, _ := ev.Data["status"].(string)
			out.TaskEnds = append(out.TaskEnds, ev.Task+":"+status)
			if obj, ok := ev.Data["error"].(map[string]any); ok {
				out.TaskErrorDetails = append(out.TaskErrorDetails, fmt.Sprintf("%s:%s:%s", ev.Task, obj["kind"], firstLine(fmt.Sprint(obj["message"]))))
				if code, ok := obj["requested_exit_code"].(float64); ok {
					out.RequestedExits = append(out.RequestedExits, int(code))
				}
			}
		case "error":
			if obj, ok := ev.Data["error"].(map[string]any); ok {
				out.RunErrors = append(out.RunErrors, fmt.Sprintf("%s:%s", obj["kind"], firstLine(fmt.Sprint(obj["message"]))))
				if code, ok := obj["requested_exit_code"].(float64); ok {
					out.RequestedExits = append(out.RequestedExits, int(code))
				}
			}
		case "cmd.end":
			out.CommandEnds = append(out.CommandEnds, fmt.Sprint(ev.Data["status"]))
		case "script.output":
			text, _ := ev.Data["text"].(string)
			out.ScriptOutput = append(out.ScriptOutput, strings.TrimSpace(text))
		}
	}
	for name := range started {
		if !ended[name] {
			out.MissingTaskEnd = append(out.MissingTaskEnd, name)
		}
	}
	for _, marker := range []string{"before", "defer", "after", "first-before", "first-defer", "first-after", "second-ran", "exitdep-before", "slow-after-command", "default-after-deps", "default-ran"} {
		for _, text := range out.ScriptOutput {
			if text == marker {
				out.Markers = append(out.Markers, marker)
				break
			}
		}
	}
	sort.Strings(out.TaskEnds)
	sort.Strings(out.MissingTaskEnd)
	sort.Strings(out.Markers)
	return out, nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
