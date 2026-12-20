package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
)

type event struct {
	Type string         `json:"type"`
	Task string         `json:"task"`
	Data map[string]any `json:"data"`
}

type summary struct {
	Scenario               string   `json:"scenario"`
	Args                   []string `json:"args"`
	TaskStartCount         int      `json:"task_start_count"`
	UniqueTaskCount        int      `json:"unique_task_count"`
	TaskStarts             []string `json:"task_starts"`
	RunEndTaskStartedCount int      `json:"run_end_task_started_count"`
	RunEndTaskInfoCount    int      `json:"run_end_task_info_count"`
	TaskInfoEventCount     int      `json:"task_info_event_count"`
	CommandCount           int      `json:"command_count"`
	ExitCode               int      `json:"exit_code"`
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
	tmp, err := os.MkdirTemp("", "zuru-run-end-task-count-*")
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

	fixture := filepath.Join(tmp, "fixture")
	if err := os.MkdirAll(fixture, 0755); err != nil {
		return err
	}
	files := map[string]string{
		"go.mod": "module fixture.test/run-end-task-count\n\ngo 1.27.0\n",
		"Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

// Default runs dependencies.
func Default() { task.Deps(A, B, A) }

// A is a dependency.
func A() {}

// B is another dependency.
func B() {}

// Extra is an explicit sibling task.
func Extra() {}
`,
	}
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(fixture, name), []byte(src), 0644); err != nil {
			return err
		}
	}

	scenarios := []struct {
		name string
		args []string
	}{
		{name: "one-explicit-with-dependencies", args: []string{"run", "-f", filepath.Join(fixture, "Taskfile.go"), "Default"}},
		{name: "two-explicit-with-dependencies", args: []string{"run", "-f", filepath.Join(fixture, "Taskfile.go"), "Default", "Extra"}},
		{name: "duplicate-explicit", args: []string{"run", "-f", filepath.Join(fixture, "Taskfile.go"), "Default", "Default"}},
		{name: "list", args: []string{"list", "-f", filepath.Join(fixture, "Taskfile.go")}},
	}

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	for _, scenario := range scenarios {
		got, err := observe(bin, scenario.name, scenario.args)
		if err != nil {
			return err
		}
		if err := enc.Encode(got); err != nil {
			return err
		}
	}
	return nil
}

func observe(bin, name string, args []string) (summary, error) {
	cmd := exec.Command(bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		return summary{}, fmt.Errorf("%s: zuru %v: %w\nstderr:\n%s\nstdout:\n%s", name, args, err, stderr.String(), stdout.String())
	}
	var events []event
	for _, line := range bytes.Split(bytes.TrimSpace(stdout.Bytes()), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var ev event
		if err := json.Unmarshal(line, &ev); err != nil {
			return summary{}, fmt.Errorf("%s: decode %q: %w", name, line, err)
		}
		events = append(events, ev)
	}

	out := summary{Scenario: name, Args: append([]string(nil), args...)}
	seen := map[string]bool{}
	for _, ev := range events {
		switch ev.Type {
		case "task.start":
			out.TaskStartCount++
			taskName, _ := ev.Data["name"].(string)
			out.TaskStarts = append(out.TaskStarts, taskName+":"+fmt.Sprint(ev.Data["origin"]))
			seen[taskName] = true
		case "task.info":
			out.TaskInfoEventCount++
		case "run.end":
			out.RunEndTaskStartedCount = int(ev.Data["task_started_count"].(float64))
			out.RunEndTaskInfoCount = int(ev.Data["task_info_count"].(float64))
			out.CommandCount = int(ev.Data["command_count"].(float64))
			out.ExitCode = int(ev.Data["exit_code"].(float64))
		}
	}
	out.UniqueTaskCount = len(seen)
	sort.Strings(out.TaskStarts)
	return out, nil
}
