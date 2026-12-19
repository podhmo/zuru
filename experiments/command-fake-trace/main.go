package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/constant"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/podhmo/minigo"
	"github.com/podhmo/minigo/runtime"
)

type result struct {
	Scenario   string `json:"scenario"`
	Mode       string `json:"mode"`
	OK         bool   `json:"ok"`
	Output     string `json:"output,omitempty"`
	Error      string `json:"error,omitempty"`
	Commands   int    `json:"commands"`
	Replayed   bool   `json:"replayed"`
	DeletedExe bool   `json:"deleted_executable"`
	Unexpected string `json:"unexpected,omitempty"`
}

type commandSpec struct {
	Argv []string
	Dir  string
}

type commandOutcome struct {
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	ExitCode int    `json:"exit_code"`
}

type traceEvent struct {
	Type     string   `json:"type"`
	Seq      int      `json:"seq"`
	Argv     []string `json:"argv"`
	Dir      string   `json:"dir"`
	Stdout   string   `json:"stdout"`
	Stderr   string   `json:"stderr"`
	ExitCode int      `json:"exit_code"`
}

type unmatchedError struct{ message string }

func (e *unmatchedError) Error() string { return e.message }

type controller struct {
	mode string
	base string

	mu       sync.Mutex
	recorded []traceEvent
	replay   map[string][]traceEvent
	used     map[string]int
	fatalErr error
}

func main() {
	var results []result

	dir, taskfile := writeFixture()
	tracePath := filepath.Join(dir, "trace.jsonl")

	recordOut, recordErr, ncommands := runScript(dir, taskfile, "record", tracePath)
	record := result{
		Scenario: "embedded-fake-trace",
		Mode:     "record",
		OK:       recordErr == nil,
		Output:   recordOut,
		Error:    cleanError(recordErr, dir),
		Commands: ncommands,
	}
	expect(&record, record.OK && record.Commands == 3, "record did not capture three commands")
	expect(&record, record.Output == wantOutput, "record output mismatch")
	expect(&record, exists(tracePath), "record did not write trace.jsonl")
	results = append(results, record)

	if err := os.Remove(filepath.Join(dir, "fake-tool")); err != nil {
		fatal(err)
	}
	replayOut, replayErr, ncommands := runScript(dir, taskfile, "replay", tracePath)
	replay := result{
		Scenario:   "embedded-fake-trace",
		Mode:       "replay-after-deleting-executable",
		OK:         replayErr == nil,
		Output:     replayOut,
		Error:      cleanError(replayErr, dir),
		Commands:   ncommands,
		Replayed:   replayErr == nil,
		DeletedExe: true,
	}
	expect(&replay, replay.OK, "replay failed: "+replay.Error)
	expect(&replay, replay.Output == record.Output, "replay output differed from record output")
	expect(&replay, replay.Commands == record.Commands, "replay command count differed")
	results = append(results, replay)

	emptyTrace := filepath.Join(dir, "empty-trace.jsonl")
	fatal(os.WriteFile(emptyTrace, nil, 0644))
	strictOut, strictErr, _ := runScript(dir, taskfile, "replay", emptyTrace)
	strict := result{
		Scenario:   "embedded-fake-trace",
		Mode:       "replay-unmatched-command",
		OK:         strictErr == nil,
		Output:     strictOut,
		Error:      cleanError(strictErr, dir),
		Replayed:   strictErr == nil,
		DeletedExe: true,
	}
	expect(&strict, !strict.OK && strings.Contains(strict.Error, "no recorded command"), "unmatched replay command did not fail strictly")
	results = append(results, strict)

	failed := false
	enc := json.NewEncoder(os.Stdout)
	for _, r := range results {
		if r.Unexpected != "" {
			failed = true
		}
		if err := enc.Encode(r); err != nil {
			fatal(err)
		}
	}
	if failed {
		os.Exit(1)
	}
}

const wantOutput = "combined:one+two\nbranch:one\ndirect\n"

func writeFixture() (dir, taskfile string) {
	dir, err := os.MkdirTemp("", "zuru-command-fake-trace-")
	fatal(err)
	src := `package main

import (
	"fmt"
	"os"
	"os/exec"
	"task"
)

func Task() {
	first, _ := task.Output("./fake-tool", "one")
	second, _ := task.Output("./fake-tool", "two")
	fmt.Println("combined:" + first + "+" + second)
	if first == "one" {
		fmt.Println("branch:one")
	} else {
		fmt.Println("branch:other")
	}
	cmd := exec.Command("./fake-tool", "direct")
	cmd.Stdout = os.Stdout
	_ = cmd.Run()
	fmt.Println()
}
`
	tool := `#!/bin/sh
case "$1" in
one) printf one ;;
two) printf two ;;
direct) printf direct ;;
*) printf unexpected ;;
esac
`
	fatal(os.WriteFile(filepath.Join(dir, "Taskfile.go"), []byte(src), 0644))
	fatal(os.WriteFile(filepath.Join(dir, "fake-tool"), []byte(tool), 0755))
	fatal(os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module fixture\n\ngo 1.27.0\n"), 0644))
	return dir, filepath.Join(dir, "Taskfile.go")
}

func runScript(dir, taskfile, mode, tracePath string) (output string, runErr error, commands int) {
	var out bytes.Buffer
	ctrl, err := newController(mode, dir, tracePath)
	if err != nil {
		return "", err, 0
	}
	e := minigo.NewEngine(dir,
		minigo.WithWorkingDir(dir),
		minigo.WithOutput(&out),
	)
	bindTaskPackage(e, ctrl)
	if err := replaceExecCommand(context.Background(), e, ctrl); err != nil {
		return "", err, 0
	}
	_, runErr = e.RunFile(context.Background(), taskfile, "Task")
	if mode == "replay" {
		if ferr := ctrl.fatal(); ferr != nil {
			runErr = ferr
		}
	}
	if mode == "record" {
		if err := ctrl.writeTrace(tracePath); err != nil {
			return "", err, 0
		}
	}
	return out.String(), runErr, ctrl.lenRecorded()
}

func newController(mode, base, tracePath string) (*controller, error) {
	c := &controller{mode: mode, base: base, used: map[string]int{}}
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
		key := c.key(commandSpec{Argv: ev.Argv, Dir: ev.Dir})
		c.replay[key] = append(c.replay[key], ev)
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

func (c *controller) lenRecorded() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.mode == "replay" {
		n := 0
		for _, nused := range c.used {
			n += nused
		}
		return n
	}
	return len(c.recorded)
}

func (c *controller) setFatal(err error) {
	c.mu.Lock()
	if c.fatalErr == nil {
		c.fatalErr = err
	}
	c.mu.Unlock()
}

func (c *controller) fatal() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.fatalErr
}

func (c *controller) key(spec commandSpec) string {
	return strings.Join(spec.Argv, "\x00") + "\x00dir=" + spec.Dir
}

func (c *controller) displayDir(dir string) string {
	if dir == "" {
		dir = c.base
	}
	if rel, err := filepath.Rel(c.base, dir); err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
		return rel
	}
	return dir
}

func (c *controller) run(spec commandSpec, stdout, stderr io.Writer) (commandOutcome, error) {
	spec.Dir = c.displayDir(spec.Dir)
	if c.mode == "replay" {
		return c.runReplay(spec, stdout, stderr)
	}
	return c.runRecord(spec, stdout, stderr)
}

func (c *controller) runReplay(spec commandSpec, stdout, stderr io.Writer) (commandOutcome, error) {
	key := c.key(spec)
	c.mu.Lock()
	events := c.replay[key]
	n := c.used[key]
	var ev traceEvent
	matched := n < len(events)
	if matched {
		ev = events[n]
		c.used[key] = n + 1
	}
	c.mu.Unlock()
	if !matched {
		err := &unmatchedError{message: fmt.Sprintf("fake command trace: no recorded command for %q dir %q", strings.Join(spec.Argv, " "), spec.Dir)}
		c.setFatal(err)
		return commandOutcome{}, err
	}
	if stdout != nil && ev.Stdout != "" {
		_, _ = io.WriteString(stdout, ev.Stdout)
	}
	if stderr != nil && ev.Stderr != "" {
		_, _ = io.WriteString(stderr, ev.Stderr)
	}
	out := commandOutcome{Stdout: ev.Stdout, Stderr: ev.Stderr, ExitCode: ev.ExitCode}
	if ev.ExitCode != 0 {
		return out, fmt.Errorf("exit status %d", ev.ExitCode)
	}
	return out, nil
}

func (c *controller) runRecord(spec commandSpec, stdout, stderr io.Writer) (commandOutcome, error) {
	if len(spec.Argv) == 0 {
		return commandOutcome{}, errors.New("empty command")
	}
	cmd := exec.Command(spec.Argv[0], spec.Argv[1:]...)
	if spec.Dir == "." {
		cmd.Dir = c.base
	} else if filepath.IsAbs(spec.Dir) {
		cmd.Dir = spec.Dir
	} else {
		cmd.Dir = filepath.Join(c.base, spec.Dir)
	}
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
	out := commandOutcome{Stdout: outb.String(), Stderr: errb.String(), ExitCode: exitCode}
	c.mu.Lock()
	c.recorded = append(c.recorded, traceEvent{
		Type:     "command",
		Seq:      len(c.recorded) + 1,
		Argv:     append([]string(nil), spec.Argv...),
		Dir:      spec.Dir,
		Stdout:   out.Stdout,
		Stderr:   out.Stderr,
		ExitCode: out.ExitCode,
	})
	c.mu.Unlock()
	return out, err
}

func bindTaskPackage(e *minigo.Engine, ctrl *controller) {
	e.Bind("task", map[string]runtime.Value{
		"Output": &runtime.BuiltinFunc{Name: "task.Output", Fn: func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
			if len(args) == 0 {
				return nil, errors.New("task.Output needs a command name")
			}
			argv, err := runtimeStrings(args)
			if err != nil {
				return nil, err
			}
			out, err := ctrl.run(commandSpec{Argv: argv}, nil, nil)
			var ev runtime.Value = runtime.NIL
			if err != nil {
				var unmatched *unmatchedError
				if errors.As(err, &unmatched) {
					return nil, err
				}
				ev = &runtime.GoValue{V: err}
			}
			return &runtime.Tuple{Elems: []runtime.Value{out.Stdout, ev}}, nil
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
		argv, err := runtimeStrings(args)
		if err != nil {
			return nil, err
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

	ctrl *controller
}

func (c *observedCmd) Run() error {
	if c == nil || c.ctrl == nil {
		return errors.New("observed command is not initialized")
	}
	_, err := c.ctrl.run(commandSpec{Argv: append([]string(nil), c.Argv...), Dir: c.Dir}, c.Stdout, c.Stderr)
	return err
}

func (c *observedCmd) Output() ([]byte, error) {
	if c.Stdout != nil {
		return nil, errors.New("exec: Stdout already set")
	}
	out, err := c.ctrl.run(commandSpec{Argv: append([]string(nil), c.Argv...), Dir: c.Dir}, nil, c.Stderr)
	return []byte(out.Stdout), err
}

func (c *observedCmd) CombinedOutput() ([]byte, error) {
	if c.Stdout != nil {
		return nil, errors.New("exec: Stdout already set")
	}
	if c.Stderr != nil {
		return nil, errors.New("exec: Stderr already set")
	}
	out, err := c.ctrl.run(commandSpec{Argv: append([]string(nil), c.Argv...), Dir: c.Dir}, nil, nil)
	return []byte(out.Stdout + out.Stderr), err
}

func (c *observedCmd) String() string { return strings.Join(c.Argv, " ") }

func runtimeStrings(args []runtime.Value) ([]string, error) {
	out := make([]string, len(args))
	for i, a := range args {
		s, ok := runtimeString(a)
		if !ok {
			return nil, fmt.Errorf("arg %d must be a string, got %T", i+1, a)
		}
		out[i] = s
	}
	return out, nil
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

func cleanError(err error, dir string) string {
	if err == nil {
		return ""
	}
	return strings.ReplaceAll(err.Error(), dir, "$DIR")
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func expect(r *result, ok bool, message string) {
	if !ok && r.Unexpected == "" {
		r.Unexpected = message
	}
}

func fatal(err error) {
	if err != nil {
		panic(err)
	}
}
