package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/constant"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/podhmo/minigo"
	"github.com/podhmo/minigo/runtime"
)

type outcome struct {
	Scenario      string         `json:"scenario"`
	OK            bool           `json:"ok"`
	Iterations    int            `json:"iterations,omitempty"`
	Correct       int            `json:"correct,omitempty"`
	Swapped       int            `json:"swapped,omitempty"`
	Other         int            `json:"other,omitempty"`
	RecordOrder   []string       `json:"record_order,omitempty"`
	ExampleOutput string         `json:"example_output,omitempty"`
	ExampleError  string         `json:"example_error,omitempty"`
	Details       map[string]int `json:"details,omitempty"`
	Unexpected    string         `json:"unexpected,omitempty"`
}

type traceEvent struct {
	Type     string   `json:"type"`
	Seq      int      `json:"seq"`
	Argv     []string `json:"argv"`
	Dir      string   `json:"dir"`
	Env      []string `json:"env"`
	Stdout   string   `json:"stdout"`
	Stderr   string   `json:"stderr"`
	ExitCode int      `json:"exit_code"`
}

type controller struct {
	mode     string
	keyMode  string
	base     string
	replay   map[string][]traceEvent
	used     map[string]int
	recorded []traceEvent
	mu       sync.Mutex
	rnd      *rand.Rand
}

func main() {
	dir, taskfile := writeFixture()
	tracePath := filepath.Join(dir, "trace.jsonl")

	recordOut, recordErr, events := runScript(dir, taskfile, "record", "env", tracePath)
	record := outcome{Scenario: "record-parallel-same-argv", OK: recordErr == nil, ExampleOutput: recordOut, ExampleError: errorString(recordErr), RecordOrder: completionRoles(events)}
	expect(&record, recordErr == nil, "record failed: "+errorString(recordErr))
	expect(&record, hasMapping(recordOut, "a:a") && hasMapping(recordOut, "b:b"), "record output did not preserve roles")
	expect(&record, len(events) == 2, "record did not capture both commands")
	expect(&record, len(record.RecordOrder) == 2 && record.RecordOrder[0] == "b" && record.RecordOrder[1] == "a", "fixture did not record b before a: "+strings.Join(record.RecordOrder, ","))

	iterations := 30
	legacy := replayScenario(tracePath, dir, taskfile, "legacy", iterations)
	env := replayScenario(tracePath, dir, taskfile, "env", iterations)
	label := replayScenario(tracePath, dir, taskfile, "label", iterations)

	results := []outcome{record, legacy, env, label}
	failed := false
	enc := json.NewEncoder(os.Stdout)
	for _, r := range results {
		if r.Unexpected != "" {
			failed = true
		}
		if err := enc.Encode(r); err != nil {
			panic(err)
		}
	}
	if failed {
		os.Exit(1)
	}
}

func replayScenario(tracePath, dir, taskfile, keyMode string, iterations int) outcome {
	o := outcome{Scenario: "replay-key-" + keyMode, Iterations: iterations, Details: map[string]int{}}
	for i := 0; i < iterations; i++ {
		out, err, _ := runScript(dir, taskfile, "replay", keyMode, tracePath)
		if err != nil {
			o.Other++
			if o.ExampleError == "" {
				o.ExampleError = errorString(err)
			}
			continue
		}
		switch {
		case hasMapping(out, "a:a") && hasMapping(out, "b:b"):
			o.Correct++
		case hasMapping(out, "a:b") && hasMapping(out, "b:a"):
			o.Swapped++
		default:
			o.Other++
		}
		if i == 0 {
			o.ExampleOutput = out
		}
	}
	o.Details["correct"] = o.Correct
	o.Details["swapped"] = o.Swapped
	o.Details["other"] = o.Other
	o.OK = o.Other == 0
	if keyMode == "legacy" {
		expect(&o, o.Swapped > 0, "argv+dir+occurrence never swapped roles in parallel replay")
	} else {
		expect(&o, o.Correct == iterations, keyMode+" key did not preserve roles in every replay")
	}
	return o
}

func writeFixture() (dir, taskfile string) {
	dir, err := os.MkdirTemp("", "zuru-parallel-command-replay-")
	fatal(err)
	src := `package main

import (
	"fmt"
	"os/exec"
	"parallel"
)

func UseA() {
	cmd := exec.Command("./fake-tool", "same")
	cmd.Env = []string{"FIXTURE_ROLE=a", "ZURU_FAKE_LABEL=role-a"}
	out, err := cmd.Output()
	if err != nil { fmt.Println("a error") }
	fmt.Printf("a:%s\n", string(out))
}

func UseB() {
	cmd := exec.Command("./fake-tool", "same")
	cmd.Env = []string{"FIXTURE_ROLE=b", "ZURU_FAKE_LABEL=role-b"}
	out, err := cmd.Output()
	if err != nil { fmt.Println("b error") }
	fmt.Printf("b:%s\n", string(out))
}

func Task() { parallel.Run2(UseA, UseB) }
`
	tool := `#!/bin/sh
if [ "$FIXTURE_ROLE" = a ]; then
	sleep 0.2
fi
printf %s "$FIXTURE_ROLE"
`
	fatal(os.WriteFile(filepath.Join(dir, "Taskfile.go"), []byte(src), 0644))
	fatal(os.WriteFile(filepath.Join(dir, "fake-tool"), []byte(tool), 0755))
	fatal(os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module fixture\n\ngo 1.27.0\n"), 0644))
	return dir, filepath.Join(dir, "Taskfile.go")
}

func runScript(dir, taskfile, mode, keyMode, tracePath string) (string, error, []traceEvent) {
	var out bytes.Buffer
	ctrl, err := newController(mode, keyMode, dir, tracePath)
	if err != nil {
		return "", err, nil
	}
	e := minigo.NewEngine(dir, minigo.WithWorkingDir(dir), minigo.WithOutput(&out))
	bindParallel(e)
	if err := replaceExecCommand(context.Background(), e, ctrl); err != nil {
		return "", err, nil
	}
	_, runErr := e.RunFile(context.Background(), taskfile, "Task")
	if mode == "record" {
		if err := ctrl.writeTrace(tracePath); err != nil {
			return "", err, nil
		}
	}
	return out.String(), runErr, ctrl.snapshotRecorded()
}

func newController(mode, keyMode, base, tracePath string) (*controller, error) {
	c := &controller{mode: mode, keyMode: keyMode, base: base, used: map[string]int{}, rnd: rand.New(rand.NewSource(time.Now().UnixNano()))}
	if mode != "replay" {
		return c, nil
	}
	f, err := os.Open(tracePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	c.replay = map[string][]traceEvent{}
	dec := json.NewDecoder(f)
	for {
		var ev traceEvent
		if err := dec.Decode(&ev); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, err
		}
		c.replay[c.key(ev.Argv, ev.Dir, ev.Env)] = append(c.replay[c.key(ev.Argv, ev.Dir, ev.Env)], ev)
	}
	return c, nil
}

func (c *controller) writeTrace(path string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	for _, ev := range c.recorded {
		if err := enc.Encode(ev); err != nil {
			return err
		}
	}
	return nil
}

func (c *controller) snapshotRecorded() []traceEvent {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]traceEvent(nil), c.recorded...)
}

func (c *controller) key(argv []string, dir string, env []string) string {
	base := strings.Join(argv, "\x00") + "\x00dir=" + displayDir(dir)
	switch c.keyMode {
	case "legacy":
		return base
	case "env":
		return base + "\x00env FIXTURE_ROLE=" + envValue(env, "FIXTURE_ROLE")
	case "label":
		return base + "\x00label=" + envValue(env, "ZURU_FAKE_LABEL")
	default:
		panic("unknown key mode " + c.keyMode)
	}
}

func (c *controller) run(argv []string, dir string, env []string, stdout, stderr io.Writer, stdin io.Reader) error {
	dir = displayDir(dir)
	if c.mode == "replay" {
		// A replayed subprocess has no real duration. Add a small random yield
		// so the fixture does not accidentally depend on spawn creation order.
		time.Sleep(time.Duration(c.rnd.Intn(3)) * time.Millisecond)
		key := c.key(argv, dir, env)
		c.mu.Lock()
		events := c.replay[key]
		n := c.used[key]
		matched := n < len(events)
		var ev traceEvent
		if matched {
			ev = events[n]
			c.used[key] = n + 1
		}
		c.mu.Unlock()
		if !matched {
			return fmt.Errorf("no recorded command for %q dir %q key-mode %s", strings.Join(argv, " "), dir, c.keyMode)
		}
		if stdout != nil {
			_, _ = io.WriteString(stdout, ev.Stdout)
		}
		if stderr != nil {
			_, _ = io.WriteString(stderr, ev.Stderr)
		}
		if ev.ExitCode != 0 {
			return fmt.Errorf("exit status %d", ev.ExitCode)
		}
		return nil
	}

	cmd := exec.Command(argv[0], argv[1:]...)
	if dir != "" && dir != "." {
		cmd.Dir = filepath.Join(c.base, dir)
	} else {
		cmd.Dir = c.base
	}
	cmd.Env = env
	cmd.Stdin = stdin
	var outb, errb bytes.Buffer
	if stdout != nil {
		cmd.Stdout = io.MultiWriter(stdout, &outb)
	} else {
		cmd.Stdout = &outb
	}
	if stderr != nil {
		cmd.Stderr = io.MultiWriter(stderr, &errb)
	} else {
		cmd.Stderr = &errb
	}
	err := cmd.Run()
	exitCode := 0
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			exitCode = ee.ExitCode()
		} else {
			exitCode = -1
		}
	}
	c.mu.Lock()
	c.recorded = append(c.recorded, traceEvent{
		Type: "command", Seq: len(c.recorded) + 1,
		Argv: append([]string(nil), argv...), Dir: dir, Env: append([]string(nil), env...),
		Stdout: outb.String(), Stderr: errb.String(), ExitCode: exitCode,
	})
	c.mu.Unlock()
	return err
}

func bindParallel(e *minigo.Engine) {
	e.Bind("parallel", map[string]runtime.Value{
		"Run2": &runtime.BuiltinFunc{Name: "parallel.Run2", Fn: func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
			if len(args) != 2 {
				return nil, fmt.Errorf("parallel.Run2 needs 2 args, got %d", len(args))
			}
			tasks := make([]*runtime.Task, 0, len(args))
			for i, fn := range args {
				fn := fn
				tasks = append(tasks, v.Spawn(&runtime.BuiltinFunc{Name: fmt.Sprintf("parallel.dep%d", i), Fn: func(v runtime.VMCaller, _ []runtime.Value) (runtime.Value, error) {
					return v.Call(fn, nil)
				}}, nil))
			}
			for _, t := range tasks {
				if err := t.Wait(); err != nil {
					return nil, err
				}
			}
			return runtime.NIL, nil
		}},
	})
}

func replaceExecCommand(ctx context.Context, e *minigo.Engine, ctrl *controller) error {
	pkg, err := e.Package(ctx, "os/exec")
	if err != nil {
		return err
	}
	pkg.Globals.Set("Command", &runtime.BuiltinFunc{Name: "exec.Command", Fn: func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
		if len(args) == 0 {
			return nil, errors.New("exec.Command needs a command name")
		}
		argv := make([]string, len(args))
		for i, a := range args {
			s, ok := runtimeString(a)
			if !ok {
				return nil, fmt.Errorf("arg %d must be a string", i+1)
			}
			argv[i] = s
		}
		return &runtime.GoValue{V: &observedCmd{Argv: argv, ctrl: ctrl}}, nil
	}})
	return nil
}

type observedCmd struct {
	Argv   []string
	Env    []string
	Dir    string
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	ctrl   *controller
}

func (c *observedCmd) Output() ([]byte, error) {
	var out bytes.Buffer
	err := c.ctrl.run(append([]string(nil), c.Argv...), c.Dir, append([]string(nil), c.Env...), &out, c.Stderr, c.Stdin)
	return out.Bytes(), err
}

func (c *observedCmd) Run() error {
	return c.ctrl.run(append([]string(nil), c.Argv...), c.Dir, append([]string(nil), c.Env...), c.Stdout, c.Stderr, c.Stdin)
}

func runtimeString(v runtime.Value) (string, bool) {
	if n, ok := v.(*runtime.Named); ok {
		v = n.V
	}
	if u, ok := v.(*runtime.UConst); ok {
		if u.V.Kind() == constant.String {
			return constant.StringVal(u.V), true
		}
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}

func displayDir(dir string) string {
	if dir == "" {
		return "."
	}
	return dir
}

func envValue(env []string, name string) string {
	prefix := name + "="
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			return strings.TrimPrefix(kv, prefix)
		}
	}
	return ""
}

func completionRoles(events []traceEvent) []string {
	out := make([]string, 0, len(events))
	for _, ev := range events {
		out = append(out, envValue(ev.Env, "FIXTURE_ROLE"))
	}
	return out
}

func hasMapping(output, mapping string) bool {
	for _, line := range strings.Split(output, "\n") {
		if line == mapping {
			return true
		}
	}
	return false
}

func expect(o *outcome, ok bool, message string) {
	if !ok && o.Unexpected == "" {
		o.Unexpected = message
	}
}

func errorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func fatal(err error) {
	if err != nil {
		panic(err)
	}
}
