package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/constant"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"

	"github.com/podhmo/minigo"
	"github.com/podhmo/minigo/runtime"
)

type outputEvent struct {
	Seq    int    `json:"seq"`
	Stream string `json:"stream"`
	Text   string `json:"text"`
}

type recorder struct {
	stream string
	mu     sync.Mutex
	events []outputEvent
}

func newRecorder(stream string) *recorder {
	return &recorder{stream: stream}
}

func (r *recorder) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, outputEvent{Seq: len(r.events) + 1, Stream: r.stream, Text: string(p)})
	return len(p), nil
}

func (r *recorder) text() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var b strings.Builder
	for _, ev := range r.events {
		b.WriteString(ev.Text)
	}
	return b.String()
}

func (r *recorder) snapshot() []outputEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]outputEvent(nil), r.events...)
}

type effectEvent struct {
	Type   string   `json:"type"`
	Op     string   `json:"op,omitempty"`
	Path   string   `json:"path,omitempty"`
	Argv   []string `json:"argv,omitempty"`
	Dir    string   `json:"dir,omitempty"`
	Status string   `json:"status,omitempty"`
	Note   string   `json:"note,omitempty"`
}

type effectRecorder struct {
	mu     sync.Mutex
	events []effectEvent
}

func (r *effectRecorder) emit(ev effectEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, ev)
}

func (r *effectRecorder) snapshot() []effectEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]effectEvent(nil), r.events...)
}

type outcome struct {
	Scenario      string            `json:"scenario"`
	OK            bool              `json:"ok"`
	Error         string            `json:"error,omitempty"`
	EngineOutput  string            `json:"engine_output,omitempty"`
	EngineEvents  []outputEvent     `json:"engine_events,omitempty"`
	StderrEvents  []outputEvent     `json:"stderr_events,omitempty"`
	ProcessStderr string            `json:"process_stderr,omitempty"`
	EffectEvents  []effectEvent     `json:"effect_events,omitempty"`
	Files         map[string]string `json:"files,omitempty"`
	Unexpected    string            `json:"unexpected,omitempty"`
}

type patchFunc func(context.Context, *minigo.Engine) error

type runResult struct {
	stdout        *recorder
	processStderr string
	err           error
}

func main() {
	var results []outcome
	results = append(results, baselineOutputScenario())
	results = append(results, stderrFacadeScenario())
	results = append(results, execBaselineScenario())
	results = append(results, execProxyCoreScenario())
	results = append(results, execProxyEnvScenario())
	results = append(results, execProxyContextCancelScenario())
	results = append(results, execCommandContextGapScenario())
	results = append(results, fileBaselineScenario())
	results = append(results, fileProxyScenario())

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

func baselineOutputScenario() outcome {
	dir, taskfile, _ := writeFixture("baseline-output", outputScript())
	r := runScript(dir, taskfile, nil)
	o := baseOutcome("baseline-output", r)
	expect(&o, r.err == nil, "baseline output script failed: "+o.Error)
	for _, want := range []string{"fmt-print\n", "fmt-println\n", "fmt-printf\n", "fmt-fprint-stdout\n", "stdout-writestring\n", "stdout-write\n", "stdout-io-copy\n"} {
		expect(&o, strings.Contains(o.EngineOutput, want), "engine output missing "+strconv.Quote(want))
	}
	for _, unwanted := range []string{"builtin-print", "fmt-fprint-stderr", "stderr-writestring"} {
		expect(&o, !strings.Contains(o.EngineOutput, unwanted), "engine output unexpectedly contained "+unwanted)
	}
	for _, want := range []string{"builtin-print", "builtin-println", "fmt-fprint-stderr\n", "stderr-writestring\n"} {
		expect(&o, strings.Contains(o.ProcessStderr, want), "process stderr missing "+strconv.Quote(want))
	}
	return o
}

func stderrFacadeScenario() outcome {
	dir, taskfile, tool := writeFixture("stderr-facade", stderrFacadeScript("%TOOL%"))
	replaceToolPath(taskfile, tool)

	stderrRec := newRecorder("stderr")
	patch := func(ctx context.Context, e *minigo.Engine) error {
		pkg, err := e.Package(ctx, "os")
		if err != nil {
			return err
		}
		pkg.Globals.Set("Stderr", &runtime.GoValue{V: &stderrFacade{File: os.Stderr, out: stderrRec}})
		return nil
	}
	r := runScript(dir, taskfile, patch)
	o := baseOutcome("stderr-facade-patch", r)
	o.StderrEvents = stderrRec.snapshot()
	stderrText := joinOutputEvents(o.StderrEvents)
	expect(&o, r.err == nil, "stderr facade script failed: "+o.Error)
	for _, want := range []string{"fmt-fprint-stderr\n", "stderr-writestring\n", "tool-err\n"} {
		expect(&o, strings.Contains(stderrText, want), "stderr facade events missing "+strconv.Quote(want))
	}
	expect(&o, strings.Contains(o.ProcessStderr, "builtin-after-facade"), "builtin println did not bypass the os.Stderr package facade")
	expect(&o, !strings.Contains(o.ProcessStderr, "tool-err"), "child stderr unexpectedly escaped to process stderr")
	expect(&o, strings.Contains(o.EngineOutput, "stderr-type:*os.File"), "stderr facade did not spell *os.File: "+o.EngineOutput)
	return o
}

func execBaselineScenario() outcome {
	dir, taskfile, tool := writeFixture("exec-baseline", execBaselineScript("%TOOL%"))
	replaceToolPath(taskfile, tool)
	r := runScript(dir, taskfile, nil)
	o := baseOutcome("exec-baseline", r)
	expect(&o, r.err == nil, "exec baseline script failed: "+o.Error)
	expect(&o, strings.Contains(o.EngineOutput, "tool-out\n"), "stdout-wired child output missing from engine output")
	expect(&o, strings.Contains(o.ProcessStderr, "tool-err\n"), "stderr-wired child output missing from process stderr")
	expect(&o, strings.Contains(o.EngineOutput, "captured:tool-out"), "captured stdout was not visible to script control flow")
	expect(&o, countSubstring(o.EngineOutput, "tool-out\n") == 2, "wired output plus script-echoed capture should be the only stdout occurrences")
	expect(&o, len(o.EffectEvents) == 0, "baseline exec unexpectedly emitted command lifecycle events")
	return o
}

func execProxyCoreScenario() outcome {
	dir, taskfile, tool := writeFixture("exec-proxy-core", execProxyCoreScript("%TOOL%"))
	replaceToolPath(taskfile, tool)
	effects := &effectRecorder{}
	patch := patchExec(effects, dir, true)
	r := runScript(dir, taskfile, patch)
	o := baseOutcome("exec-proxy-core", r)
	o.EffectEvents = effects.snapshot()
	expect(&o, r.err == nil, "exec proxy core script failed: "+o.Error)
	expect(&o, strings.Contains(o.EngineOutput, "tool-out\n"), "proxied wired stdout missing")
	expect(&o, strings.Contains(o.EngineOutput, "captured:tool-out"), "proxied Output capture missing")
	expect(&o, strings.Contains(o.EngineOutput, "start-wait:"), "proxied Start/Wait script did not complete")
	expect(&o, countEffect(o.EffectEvents, "cmd.start") == 4, "proxied cmd.start count mismatch")
	expect(&o, countEffect(o.EffectEvents, "cmd.end") == 4, "proxied cmd.end count mismatch")
	expect(&o, hasEffectWithNote(o.EffectEvents, "context"), "patched CommandContext was not observed")
	return o
}

func execProxyEnvScenario() outcome {
	dir, taskfile, tool := writeFixture("exec-proxy-env", execProxyEnvScript("%TOOL%"))
	replaceToolPath(taskfile, tool)
	effects := &effectRecorder{}
	r := runScript(dir, taskfile, patchExec(effects, dir, true))
	o := baseOutcome("exec-proxy-env-assignment", r)
	o.EffectEvents = effects.snapshot()
	expect(&o, r.err == nil, "cmd.Env assignment through the proxy failed: "+o.Error)
	expect(&o, strings.Contains(o.EngineOutput, "env:from-script\n"), "cmd.Env assignment did not reach the child: "+o.EngineOutput)
	return o
}

func execProxyContextCancelScenario() outcome {
	dir, taskfile, tool := writeFixture("exec-proxy-context-cancel", execProxyContextCancelScript("%TOOL%"))
	replaceToolPath(taskfile, tool)
	effects := &effectRecorder{}
	r := runScript(dir, taskfile, patchExec(effects, dir, true))
	o := baseOutcome("exec-proxy-context-cancel", r)
	o.EffectEvents = effects.snapshot()
	expect(&o, r.err == nil, "context cancel script failed: "+o.Error)
	expect(&o, strings.Contains(o.EngineOutput, "ctx-err:true\n"), "cancelled context did not make the proxied command fail: "+o.EngineOutput)
	expect(&o, countEffect(o.EffectEvents, "cmd.start") == 1 && countEffect(o.EffectEvents, "cmd.end") == 1, "cancelled proxied command was not observed")
	return o
}

func execCommandContextGapScenario() outcome {
	dir, taskfile, tool := writeFixture("exec-context-gap", execCommandContextScript("%TOOL%"))
	replaceToolPath(taskfile, tool)
	effects := &effectRecorder{}
	r := runScript(dir, taskfile, patchExec(effects, dir, false))
	o := baseOutcome("exec-commandcontext-unpatched", r)
	o.EffectEvents = effects.snapshot()
	expect(&o, r.err == nil, "CommandContext gap script failed: "+o.Error)
	expect(&o, strings.Contains(o.EngineOutput, "tool-out\n"), "unpatched CommandContext stdout missing")
	expect(&o, strings.Contains(o.ProcessStderr, "tool-err\n"), "unpatched CommandContext stderr missing")
	expect(&o, len(o.EffectEvents) == 0, "unpatched CommandContext unexpectedly emitted observer events")
	return o
}

func fileBaselineScenario() outcome {
	dir, taskfile, _ := writeFixture("file-baseline", fileScript(false))
	r := runScript(dir, taskfile, nil)
	o := baseOutcome("file-baseline", r)
	o.Files = readFiles(dir, "renamed.txt", "created.txt", "openfile.txt")
	expect(&o, r.err == nil, "file baseline script failed: "+o.Error)
	expect(&o, o.Files["renamed.txt"] == "write", "WriteFile+Rename result mismatch")
	expect(&o, o.Files["created.txt"] == "created", "Create+WriteString result mismatch")
	expect(&o, o.Files["openfile.txt"] == "openfile", "OpenFile+WriteString result mismatch")
	expect(&o, len(o.EffectEvents) == 0, "baseline file mutation unexpectedly emitted events")
	return o
}

func fileProxyScenario() outcome {
	dir, taskfile, _ := writeFixture("file-proxy", fileScript(true))
	effects := &effectRecorder{}
	patch := func(ctx context.Context, e *minigo.Engine) error {
		return patchOSMutators(ctx, e, effects, dir)
	}
	r := runScript(dir, taskfile, patch)
	o := baseOutcome("file-proxy-selected-mutators", r)
	o.EffectEvents = effects.snapshot()
	o.Files = readFiles(dir, "renamed.txt", "created.txt", "openfile.txt")
	expect(&o, r.err == nil, "file proxy script failed: "+o.Error)
	for _, op := range []string{"writefile", "mkdir", "create", "write", "rename", "remove"} {
		expect(&o, hasEffectOp(o.EffectEvents, op), "selected mutator did not emit op "+op)
	}
	expect(&o, !hasEffectOp(o.EffectEvents, "openfile"), "unpatched OpenFile unexpectedly emitted an event")
	expect(&o, o.Files["openfile.txt"] == "openfile", "unpatched OpenFile mutation did not happen")
	expect(&o, strings.Contains(o.EngineOutput, "created-type:*os.File"), "observed file did not spell *os.File: "+o.EngineOutput)
	return o
}

func outputScript() string {
	return `package main

import (
	"fmt"
	"io"
	"os"
	"strings"
)

func Task() {
	print("builtin-print")
	println("builtin-println")
	fmt.Print("fmt-print\n")
	fmt.Println("fmt-println")
	fmt.Printf("fmt-printf\n")
	fmt.Fprint(os.Stdout, "fmt-fprint-stdout\n")
	_, _ = os.Stdout.WriteString("stdout-writestring\n")
	_, _ = os.Stdout.Write([]byte("stdout-write\n"))
	_, _ = io.Copy(os.Stdout, strings.NewReader("stdout-io-copy\n"))
	fmt.Fprint(os.Stderr, "fmt-fprint-stderr\n")
	_, _ = os.Stderr.WriteString("stderr-writestring\n")
}
`
}

func stderrFacadeScript(tool string) string {
	return `package main

import (
	"fmt"
	"os"
	"os/exec"
)

func Task() {
	fmt.Printf("stderr-type:%T\n", os.Stderr)
	fmt.Fprint(os.Stderr, "fmt-fprint-stderr\n")
	_, _ = os.Stderr.WriteString("stderr-writestring\n")
	cmd := exec.Command(` + tool + `, "err")
	cmd.Stderr = os.Stderr
	err := cmd.Run()
	fmt.Printf("run-err:%v\n", err)
	println("builtin-after-facade")
}
`
}

func execBaselineScript(tool string) string {
	return `package main

import (
	"fmt"
	"os"
	"os/exec"
)

func Task() {
	cmd := exec.Command(` + tool + `, "both")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	err := cmd.Run()
	fmt.Printf("run-err:%v\n", err)

	capturedCmd := exec.Command(` + tool + `, "out")
	out, err2 := capturedCmd.Output()
	fmt.Printf("captured:%s err:%v\n", string(out), err2)

	discardCmd := exec.Command(` + tool + `, "out")
	_ = discardCmd.Run()
}
`
}

func execProxyCoreScript(tool string) string {
	return `package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
)

func Task() {
	cmd := exec.Command(` + tool + `, "both")
	fmt.Printf("cmd-type:%T\n", cmd)
	cmd.Dir = "sub"
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	err := cmd.Run()
	fmt.Printf("run:%v\n", err)

	outCmd := exec.Command(` + tool + `, "out")
	out, err2 := outCmd.Output()
	fmt.Printf("captured:%s err:%v\n", string(out), err2)

	startCmd := exec.Command(` + tool + `, "out")
	startCmd.Dir = "sub"
	startCmd.Stdout = os.Stdout
	errStart := startCmd.Start()
	errWait := startCmd.Wait()
	fmt.Printf("start-wait:%v/%v\n", errStart, errWait)

	ctx := context.Background()
	ctxCmd := exec.CommandContext(ctx, ` + tool + `, "out")
	ctxCmd.Stdout = os.Stdout
	_ = ctxCmd.Run()
}
`
}

func execProxyEnvScript(tool string) string {
	return `package main

import (
	"os"
	"os/exec"
)

func Task() {
	cmd := exec.Command(` + tool + `, "env")
	cmd.Dir = "sub"
	cmd.Env = []string{"FIXTURE_ENV=from-script"}
	cmd.Stdout = os.Stdout
	_ = cmd.Run()
}
`
}

func execProxyContextCancelScript(tool string) string {
	return `package main

import (
	"context"
	"fmt"
	"os/exec"
)

func Task() {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cmd := exec.CommandContext(ctx, ` + tool + `, "out")
	err := cmd.Run()
	fmt.Printf("ctx-err:%v\n", err != nil)
}
`
}

func execCommandContextScript(tool string) string {
	return `package main

import (
	"context"
	"os"
	"os/exec"
)

func Task() {
	ctx := context.Background()
	cmd := exec.CommandContext(ctx, ` + tool + `, "both")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	_ = cmd.Run()
}
`
}

func fileScript(includeTypePrint bool) string {
	typePrint := ""
	fmtImport := ""
	if includeTypePrint {
		typePrint = "\n\tfmt.Printf(\"created-type:%T\\n\", f)"
		fmtImport = "\n\t\"fmt\""
	}
	return `package main

import (` + fmtImport + `
	"os"
)

func Task() {
	_ = os.WriteFile("write.txt", []byte("write"), 0644)
	_ = os.Mkdir("mkdir", 0755)
	f, err := os.Create("created.txt")
	if err == nil {
		_, _ = f.WriteString("created")` + typePrint + `
		_ = f.Close()
	}
	_ = os.Rename("write.txt", "renamed.txt")
	_ = os.Remove("mkdir")
	af, err2 := os.OpenFile("openfile.txt", os.O_CREATE|os.O_WRONLY, 0644)
	if err2 == nil {
		_, _ = af.WriteString("openfile")
		_ = af.Close()
	}
}
`
}

func writeFixture(slug, taskSrc string) (dir, taskfile, tool string) {
	dir, err := os.MkdirTemp("", "zuru-output-interception-"+slug+"-")
	must(err)
	must(os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module fixture.test/output\n\ngo 1.27.0\n"), 0644))
	taskfile = filepath.Join(dir, "Taskfile.go")
	must(os.WriteFile(taskfile, []byte(taskSrc), 0644))
	tool = filepath.Join(dir, "fake-tool")
	toolSrc := `#!/bin/sh
case "$1" in
out) printf 'tool-out\n' ;;
err) printf 'tool-err\n' >&2 ;;
both) printf 'tool-out\n'; printf 'tool-err\n' >&2 ;;
env) printf 'env:%s\n' "$FIXTURE_ENV" ;;
*) printf 'tool-unexpected\n' ;;
esac
`
	must(os.WriteFile(tool, []byte(toolSrc), 0755))
	must(os.Mkdir(filepath.Join(dir, "sub"), 0755))
	return dir, taskfile, tool
}

func replaceToolPath(taskfile, tool string) {
	b, err := os.ReadFile(taskfile)
	must(err)
	b = []byte(strings.ReplaceAll(string(b), "%TOOL%", strconv.Quote(tool)))
	must(os.WriteFile(taskfile, b, 0644))
}

func runScript(dir, taskfile string, patch patchFunc) runResult {
	stdoutRec := newRecorder("stdout")
	e := minigo.NewEngine(dir,
		minigo.WithWorkingDir(dir),
		minigo.WithOutput(stdoutRec),
	)
	processStderr, err := captureProcessStderr(func() error {
		ctx := context.Background()
		if patch != nil {
			if err := patch(ctx, e); err != nil {
				return err
			}
		}
		_, err := e.RunFile(ctx, taskfile, "Task")
		return err
	})
	return runResult{stdout: stdoutRec, processStderr: processStderr, err: err}
}

func captureProcessStderr(fn func() error) (string, error) {
	old := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		return "", err
	}
	os.Stderr = w
	outc := make(chan string, 1)
	go func() {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, r)
		outc <- buf.String()
	}()
	runErr := fn()
	_ = w.Close()
	os.Stderr = old
	s := <-outc
	_ = r.Close()
	return s, runErr
}

func baseOutcome(scenario string, r runResult) outcome {
	return outcome{
		Scenario:      scenario,
		OK:            r.err == nil,
		Error:         cleanError(r.err),
		EngineOutput:  r.stdout.text(),
		EngineEvents:  r.stdout.snapshot(),
		ProcessStderr: r.processStderr,
	}
}

type stderrFacade struct {
	*os.File
	out *recorder
}

func (w *stderrFacade) Write(p []byte) (int, error) { return w.out.Write(p) }
func (w *stderrFacade) WriteString(s string) (int, error) {
	return w.out.Write([]byte(s))
}
func (w *stderrFacade) ReadFrom(r io.Reader) (int64, error) { return io.Copy(w.out, r) }
func (w *stderrFacade) APIType() reflect.Type               { return reflect.TypeFor[*os.File]() }
func (w *stderrFacade) UnwrapHost() any                     { return w.File }

type observedCmd struct {
	argv   []string
	Dir    string
	Env    []string
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer

	ctrl    *commandObserver
	cmd     *exec.Cmd
	factory string
	ctx     context.Context
}

type commandObserver struct {
	base string
	rec  *effectRecorder
}

func patchExec(rec *effectRecorder, base string, includeContext bool) patchFunc {
	return func(ctx context.Context, e *minigo.Engine) error {
		pkg, err := e.Package(ctx, "os/exec")
		if err != nil {
			return err
		}
		ctrl := &commandObserver{base: base, rec: rec}
		pkg.Globals.Set("Command", &runtime.BuiltinFunc{Name: "exec.Command", Fn: func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
			argv, err := runtimeStrings(args)
			if err != nil {
				return nil, err
			}
			return &runtime.GoValue{V: &observedCmd{argv: argv, ctrl: ctrl}}, nil
		}})
		if includeContext {
			pkg.Globals.Set("CommandContext", &runtime.BuiltinFunc{Name: "exec.CommandContext", Fn: func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
				if len(args) < 2 {
					return nil, errors.New("exec.CommandContext needs a context and a name")
				}
				ctxArg, err := runtimeContext(args[0])
				if err != nil {
					return nil, err
				}
				argv, err := runtimeStrings(args[1:])
				if err != nil {
					return nil, err
				}
				return &runtime.GoValue{V: &observedCmd{argv: argv, ctrl: ctrl, factory: "context", ctx: ctxArg}}, nil
			}})
		}
		return nil
	}
}

// observedCmd.factory is intentionally small: it proves the replacement was
// reached without attempting to reproduce exec.Cmd's whole public surface.
func (c *observedCmd) prepare() *exec.Cmd {
	var cmd *exec.Cmd
	if c.ctx != nil {
		cmd = exec.CommandContext(c.ctx, c.argv[0], c.argv[1:]...)
	} else {
		cmd = exec.Command(c.argv[0], c.argv[1:]...)
	}
	cmd.Dir = c.ctrl.resolveDir(c.Dir)
	cmd.Env = c.Env
	cmd.Stdin = c.Stdin
	cmd.Stdout = c.Stdout
	cmd.Stderr = c.Stderr
	return cmd
}

func (c *observedCmd) Run() error {
	c.emitStart()
	cmd := c.prepare()
	err := cmd.Run()
	c.emitEnd(err)
	return err
}

func (c *observedCmd) Start() error {
	c.emitStart()
	cmd := c.prepare()
	err := cmd.Start()
	if err != nil {
		c.emitEnd(err)
		return err
	}
	c.cmd = cmd
	return nil
}

func (c *observedCmd) Wait() error {
	if c.cmd == nil {
		return errors.New("exec: not started")
	}
	err := c.cmd.Wait()
	c.emitEnd(err)
	return err
}

func (c *observedCmd) Output() ([]byte, error) {
	if c.Stdout != nil {
		return nil, errors.New("exec: Stdout already set")
	}
	c.emitStart()
	cmd := c.prepare()
	out, err := cmd.Output()
	c.emitEnd(err)
	return out, err
}

func (c *observedCmd) CombinedOutput() ([]byte, error) {
	if c.Stdout != nil {
		return nil, errors.New("exec: Stdout already set")
	}
	if c.Stderr != nil {
		return nil, errors.New("exec: Stderr already set")
	}
	c.emitStart()
	cmd := c.prepare()
	out, err := cmd.CombinedOutput()
	c.emitEnd(err)
	return out, err
}

func (c *observedCmd) String() string        { return strings.Join(c.argv, " ") }
func (c *observedCmd) APIType() reflect.Type { return reflect.TypeFor[*exec.Cmd]() }

func (c *observedCmd) emitStart() {
	c.ctrl.rec.emit(effectEvent{Type: "cmd.start", Argv: append([]string(nil), c.argv...), Dir: c.ctrl.displayDir(c.Dir), Note: c.factory})
}

func (c *observedCmd) emitEnd(err error) {
	status := "success"
	if err != nil {
		status = "error"
	}
	c.ctrl.rec.emit(effectEvent{Type: "cmd.end", Argv: append([]string(nil), c.argv...), Dir: c.ctrl.displayDir(c.Dir), Status: status, Note: c.factory})
}

func (o *commandObserver) resolveDir(dir string) string {
	if dir == "" {
		return o.base
	}
	if filepath.IsAbs(dir) {
		return dir
	}
	return filepath.Join(o.base, dir)
}

func (o *commandObserver) displayDir(dir string) string {
	if dir == "" {
		return "."
	}
	return dir
}

func patchOSMutators(ctx context.Context, e *minigo.Engine, rec *effectRecorder, base string) error {
	pkg, err := e.Package(ctx, "os")
	if err != nil {
		return err
	}
	resolve := func(path string) string {
		if filepath.IsAbs(path) {
			return path
		}
		return filepath.Join(base, path)
	}
	emit := func(op, path, status string) {
		rec.emit(effectEvent{Type: "effect", Op: op, Path: path, Status: status})
	}
	pkg.Globals.Set("WriteFile", &runtime.BuiltinFunc{Name: "os.WriteFile", Fn: func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
		if len(args) != 3 {
			return nil, fmt.Errorf("os.WriteFile needs 3 args, got %d", len(args))
		}
		path, err := runtimeString(args[0])
		if err != nil {
			return nil, err
		}
		data, err := runtimeBytes(args[1])
		if err != nil {
			return nil, err
		}
		perm, err := runtimeInt(args[2])
		if err != nil {
			return nil, err
		}
		emit("writefile", path, "start")
		err = os.WriteFile(resolve(path), data, fs.FileMode(perm))
		emit("writefile", path, statusOf(err))
		return errValue(err), nil
	}})
	pkg.Globals.Set("Mkdir", &runtime.BuiltinFunc{Name: "os.Mkdir", Fn: func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
		path, err := runtimeString(args[0])
		if err != nil {
			return nil, err
		}
		perm, err := runtimeInt(args[1])
		if err != nil {
			return nil, err
		}
		emit("mkdir", path, "start")
		err = os.Mkdir(resolve(path), fs.FileMode(perm))
		emit("mkdir", path, statusOf(err))
		return errValue(err), nil
	}})
	pkg.Globals.Set("Create", &runtime.BuiltinFunc{Name: "os.Create", Fn: func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
		path, err := runtimeString(args[0])
		if err != nil {
			return nil, err
		}
		emit("create", path, "start")
		f, err := os.Create(resolve(path))
		emit("create", path, statusOf(err))
		return &runtime.Tuple{Elems: []runtime.Value{&runtime.GoValue{V: &observedFile{File: f, name: path, rec: rec}}, errValue(err)}}, nil
	}})
	pkg.Globals.Set("Rename", &runtime.BuiltinFunc{Name: "os.Rename", Fn: func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
		oldp, err := runtimeString(args[0])
		if err != nil {
			return nil, err
		}
		newp, err := runtimeString(args[1])
		if err != nil {
			return nil, err
		}
		emit("rename", oldp+"->"+newp, "start")
		err = os.Rename(resolve(oldp), resolve(newp))
		emit("rename", oldp+"->"+newp, statusOf(err))
		return errValue(err), nil
	}})
	pkg.Globals.Set("Remove", &runtime.BuiltinFunc{Name: "os.Remove", Fn: func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
		path, err := runtimeString(args[0])
		if err != nil {
			return nil, err
		}
		emit("remove", path, "start")
		err = os.Remove(resolve(path))
		emit("remove", path, statusOf(err))
		return errValue(err), nil
	}})
	return nil
}

type observedFile struct {
	*os.File
	name string
	rec  *effectRecorder
}

func (f *observedFile) Write(p []byte) (int, error) {
	f.rec.emit(effectEvent{Type: "effect", Op: "write", Path: f.name, Status: "start"})
	n, err := f.File.Write(p)
	f.rec.emit(effectEvent{Type: "effect", Op: "write", Path: f.name, Status: statusOf(err)})
	return n, err
}

func (f *observedFile) WriteString(s string) (int, error) {
	f.rec.emit(effectEvent{Type: "effect", Op: "write", Path: f.name, Status: "start"})
	n, err := f.File.WriteString(s)
	f.rec.emit(effectEvent{Type: "effect", Op: "write", Path: f.name, Status: statusOf(err)})
	return n, err
}

func (f *observedFile) Name() string          { return f.name }
func (f *observedFile) APIType() reflect.Type { return reflect.TypeFor[*os.File]() }
func (f *observedFile) UnwrapHost() any       { return f.File }

func runtimeContext(v runtime.Value) (context.Context, error) {
	v = unwrapValue(v)
	if g, ok := v.(*runtime.GoValue); ok {
		v = g.V
	}
	if c, ok := v.(context.Context); ok {
		return c, nil
	}
	return nil, fmt.Errorf("not a context.Context: %T", v)
}

func runtimeStrings(args []runtime.Value) ([]string, error) {
	out := make([]string, len(args))
	for i, a := range args {
		s, err := runtimeString(a)
		if err != nil {
			return nil, fmt.Errorf("arg %d: %w", i+1, err)
		}
		out[i] = s
	}
	return out, nil
}

func runtimeString(v runtime.Value) (string, error) {
	v = unwrapValue(v)
	if u, ok := v.(*runtime.UConst); ok {
		if u.V.Kind() == constant.String {
			return constant.StringVal(u.V), nil
		}
		return "", fmt.Errorf("not a string constant")
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("not a string: %T", v)
	}
	return s, nil
}

func runtimeBytes(v runtime.Value) ([]byte, error) {
	v = unwrapValue(v)
	switch x := v.(type) {
	case string:
		return []byte(x), nil
	case []byte:
		return x, nil
	case *runtime.Slice:
		out := make([]byte, len(x.Elems))
		for i, e := range x.Elems {
			n, err := runtimeInt(e)
			if err != nil {
				return nil, err
			}
			out[i] = byte(n)
		}
		return out, nil
	}
	rv := reflect.ValueOf(v)
	if rv.IsValid() && rv.Kind() == reflect.Slice && rv.Type().Elem().Kind() == reflect.Uint8 {
		return rv.Bytes(), nil
	}
	return nil, fmt.Errorf("not bytes: %T", v)
}

func runtimeInt(v runtime.Value) (int64, error) {
	v = unwrapValue(v)
	if u, ok := v.(*runtime.UConst); ok {
		if u.V.Kind() == constant.Int {
			i, ok := constant.Int64Val(u.V)
			if ok {
				return i, nil
			}
		}
	}
	switch x := v.(type) {
	case int64:
		return x, nil
	case int:
		return int64(x), nil
	case int32:
		return int64(x), nil
	case uint64:
		return int64(x), nil
	}
	return 0, fmt.Errorf("not an int: %T", v)
}

func unwrapValue(v runtime.Value) runtime.Value {
	if n, ok := v.(*runtime.Named); ok {
		return n.V
	}
	return v
}

func errValue(err error) runtime.Value {
	if err == nil {
		return runtime.NIL
	}
	return &runtime.GoValue{V: err}
}

func statusOf(err error) string {
	if err != nil {
		return "error"
	}
	return "success"
}

func readFiles(dir string, names ...string) map[string]string {
	out := map[string]string{}
	for _, name := range names {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err == nil {
			out[name] = string(b)
		}
	}
	return out
}

func joinOutputEvents(events []outputEvent) string {
	var b strings.Builder
	for _, ev := range events {
		b.WriteString(ev.Text)
	}
	return b.String()
}

func countSubstring(s, sub string) int { return strings.Count(s, sub) }

func countEffect(events []effectEvent, typ string) int {
	count := 0
	for _, ev := range events {
		if ev.Type == typ {
			count++
		}
	}
	return count
}

func hasEffectWithNote(events []effectEvent, value string) bool {
	for _, ev := range events {
		if ev.Note == value {
			return true
		}
	}
	return false
}

func hasEffectOp(events []effectEvent, op string) bool {
	for _, ev := range events {
		if ev.Op == op {
			return true
		}
	}
	return false
}

func cleanError(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func expect(r *outcome, ok bool, message string) {
	if !ok && r.Unexpected == "" {
		r.Unexpected = message
	}
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}
