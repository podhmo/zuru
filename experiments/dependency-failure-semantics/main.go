package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type event struct {
	Type string         `json:"type"`
	Task string         `json:"task"`
	Span string         `json:"span_id"`
	Data map[string]any `json:"data"`
}

type processInfo struct {
	PID  int    `json:"pid"`
	PPID int    `json:"ppid"`
	Args string `json:"args"`
}

type summary struct {
	Scenario          string        `json:"scenario"`
	ExitCode          int           `json:"exit_code"`
	DurationMS        int64         `json:"duration_ms"`
	RunEndStatus      string        `json:"run_end_status"`
	RunEndExitCode    int           `json:"run_end_exit_code"`
	TaskStarts        []string      `json:"task_starts"`
	TaskEnds          []string      `json:"task_ends"`
	CommandEnds       []string      `json:"command_ends"`
	MissingTaskEnd    []string      `json:"missing_task_end"`
	MissingCommandEnd int           `json:"missing_command_end"`
	ErrorKinds        []string      `json:"error_kinds"`
	MatchingProcesses []processInfo `json:"matching_processes_after_exit"`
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
	tmp, err := os.MkdirTemp("", "zuru-dependency-failure-*")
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

	scenarios := []struct {
		name   string
		needle string
		body   string
	}{
		{name: "shell-sleep", needle: "4.137", body: `return task.Sh("sleep 4.137; echo slowdone")`},
		{name: "direct-sleep", needle: "4.239", body: `return task.Run("sleep", "4.239")`},
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	for _, scenario := range scenarios {
		fixture := filepath.Join(tmp, scenario.name)
		if err := writeFixture(fixture, scenario.body); err != nil {
			return err
		}
		got, err := observe(bin, scenario.name, fixture, scenario.needle)
		if err != nil {
			return err
		}
		if err := enc.Encode(got); err != nil {
			return err
		}
		cleanupProcesses(scenario.needle)
	}
	return nil
}

func writeFixture(dir, slowBody string) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	files := map[string]string{
		"go.mod": "module fixture.test/dependency-failure\n\ngo 1.27.0\n",
		"Taskfile.go": `//go:build task

package main

import (
    "github.com/podhmo/zuru/task"
)

// SlowDep keeps a subprocess alive.
func SlowDep() error {
    ` + slowBody + `
}

// FailFast fails immediately.
func FailFast() error { return task.Sh("sleep 0.2; exit 7") }

// Default runs one slow and one failing dependency.
func Default() error {
    task.Deps(FailFast, SlowDep)
    return nil
}
`,
	}
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0644); err != nil {
			return err
		}
	}
	return nil
}

func observe(bin, scenario, fixture, needle string) (summary, error) {
	cmd := exec.Command(bin, "run", "-f", filepath.Join(fixture, "Taskfile.go"))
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
			return summary{}, fmt.Errorf("%s: start zuru: %w", scenario, err)
		}
	}
	time.Sleep(150 * time.Millisecond)
	procs := matchingProcesses(needle)

	var events []event
	for _, line := range bytes.Split(bytes.TrimSpace(stdout.Bytes()), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var ev event
		if err := json.Unmarshal(line, &ev); err != nil {
			return summary{}, fmt.Errorf("%s: decode %q: %w\nstderr:\n%s", scenario, line, err, stderr.String())
		}
		events = append(events, ev)
	}

	out := summary{Scenario: scenario, ExitCode: exitCode, DurationMS: duration.Milliseconds(), MatchingProcesses: procs}
	started := map[string]bool{}
	ended := map[string]bool{}
	cmdStarts := map[string]bool{}
	cmdEnds := map[string]bool{}
	for _, ev := range events {
		switch ev.Type {
		case "run.end":
			out.RunEndStatus, _ = ev.Data["status"].(string)
			out.RunEndExitCode = int(ev.Data["exit_code"].(float64))
		case "task.start":
			name, _ := ev.Data["name"].(string)
			started[name] = true
			out.TaskStarts = append(out.TaskStarts, name+":"+fmt.Sprint(ev.Data["origin"]))
		case "task.end":
			name, _ := ev.Data["status"].(string)
			ended[ev.Task] = true
			out.TaskEnds = append(out.TaskEnds, ev.Task+":"+name)
		case "cmd.start":
			cmdStarts[ev.Span] = true
		case "cmd.end":
			cmdEnds[ev.Span] = true
			out.CommandEnds = append(out.CommandEnds, fmt.Sprint(ev.Data["status"]))
		case "error":
			if obj, ok := ev.Data["error"].(map[string]any); ok {
				out.ErrorKinds = append(out.ErrorKinds, fmt.Sprint(obj["kind"]))
			}
		}
	}
	for name := range started {
		if !ended[name] {
			out.MissingTaskEnd = append(out.MissingTaskEnd, name)
		}
	}
	for span := range cmdStarts {
		if !cmdEnds[span] {
			out.MissingCommandEnd++
		}
	}
	sort.Strings(out.TaskStarts)
	sort.Strings(out.TaskEnds)
	sort.Strings(out.MissingTaskEnd)
	return out, nil
}

func matchingProcesses(needle string) []processInfo {
	out, err := exec.Command("ps", "-eo", "pid=,ppid=,args=").Output()
	if err != nil {
		return nil
	}
	var result []processInfo
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		args := strings.Join(fields[2:], " ")
		if !strings.Contains(args, "sleep "+needle) && !strings.Contains(args, "sleep\t"+needle) {
			continue
		}
		pid, _ := strconv.Atoi(fields[0])
		ppid, _ := strconv.Atoi(fields[1])
		result = append(result, processInfo{PID: pid, PPID: ppid, Args: args})
	}
	return result
}

func cleanupProcesses(needle string) {
	for _, p := range matchingProcesses(needle) {
		_ = exec.Command("kill", strconv.Itoa(p.PID)).Run()
	}
}
