package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/podhmo/minigo"
	"github.com/podhmo/minigo/resolve"
	"github.com/podhmo/minigo/runtime"
	"github.com/podhmo/zuru/internal/events"
)

type Config struct {
	Files          []string
	DryRun         bool
	RecordCommands string
	ReplayCommands string
}

type Runner struct {
	engine       *minigo.Engine
	emitter      *events.Emitter
	ctx          context.Context
	files        []string
	dir          string
	scans        []fileScan
	tasks        map[string]TaskInfo
	dryRun       bool
	runCount     int
	commandCtrl  *commandController
	stdoutFacade *outputFacade
	stderrFacade *outputFacade

	mu          sync.Mutex
	current     invocation
	invocations map[*runtime.Task]invocation
	depStates   map[string]*depState
	waits       map[*runtime.Task]*depState
}

type invocation struct {
	spanID string
	task   string
	parent string
}

type taskCall struct {
	fn   runtime.Value
	args []runtime.Value
}

func New(ctx context.Context, emitter *events.Emitter, cfg Config) (*Runner, error) {
	files := cfg.Files
	if len(files) == 0 {
		files = []string{"Taskfile.go"}
	}
	absFiles := make([]string, 0, len(files))
	for _, file := range files {
		abs, err := filepath.Abs(file)
		if err != nil {
			return nil, err
		}
		absFiles = append(absFiles, abs)
	}
	scans, err := scanFiles(absFiles)
	if err != nil {
		return nil, err
	}
	if len(scans) == 0 {
		return nil, fmt.Errorf("no task files")
	}
	dir := filepath.Dir(scans[0].Path)
	inner, err := resolve.NewGoScanResolver(dir, resolve.BuildConfig{})
	if err != nil {
		return nil, err
	}
	declared := map[string]bool{}
	for _, scan := range scans {
		for _, path := range scan.Imports {
			declared[path] = true
		}
	}
	tracer := &tracingResolver{inner: inner, emitter: emitter, declared: declared}
	r := &Runner{
		emitter:     emitter,
		ctx:         ctx,
		files:       absFiles,
		dir:         dir,
		scans:       scans,
		tasks:       map[string]TaskInfo{},
		dryRun:      cfg.DryRun,
		depStates:   map[string]*depState{},
		waits:       map[*runtime.Task]*depState{},
		invocations: map[*runtime.Task]invocation{},
	}
	scriptOutput := events.Writer{Emitter: emitter, Stream: "stdout"}
	r.engine = minigo.NewEngine(dir,
		minigo.WithWorkingDir(dir),
		minigo.WithOutput(scriptOutput),
	).WithResolver(tracer)
	r.stdoutFacade = newOutputFacade(os.Stdout, emitter, "stdout")
	r.stderrFacade = newOutputFacade(os.Stderr, emitter, "stderr")
	var recorder *commandRecorder
	var replayer *commandReplayer
	if cfg.RecordCommands != "" && cfg.ReplayCommands != "" {
		return nil, fmt.Errorf("--record-commands and --replay-commands cannot be combined")
	}
	if cfg.RecordCommands != "" {
		var err error
		recorder, err = newCommandRecorder(cfg.RecordCommands)
		if err != nil {
			return nil, err
		}
	}
	if cfg.ReplayCommands != "" {
		var err error
		replayer, err = newCommandReplayer(cfg.ReplayCommands)
		if err != nil {
			return nil, err
		}
	}
	r.commandCtrl = &commandController{
		emitter:  emitter,
		ctx:      ctx,
		dir:      dir,
		dryRun:   cfg.DryRun,
		stdout:   r.stdoutFacade,
		stderr:   r.stderrFacade,
		recorder: recorder,
		replayer: replayer,
	}
	binds := r.taskBinds()
	for _, path := range []string{taskPkgPath, taskPkgMod} {
		r.engine.Bind(path, binds)
	}
	for _, info := range discoverTasks(scans) {
		r.tasks[info.Name] = info
	}
	r.EmitLoadEntry()
	if err := r.installEffectBoundary(); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *Runner) Close() error {
	if r.commandCtrl == nil {
		return nil
	}
	if err := r.commandCtrl.traceErr(); err != nil {
		return err
	}
	return r.commandCtrl.recorder.Close()
}

func (r *Runner) Dir() string { return r.dir }
func (r *Runner) Files() []string {
	return append([]string(nil), r.files...)
}

func (r *Runner) Tasks() []TaskInfo {
	out := make([]TaskInfo, 0, len(r.tasks))
	for _, info := range r.tasks {
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (r *Runner) EmitLoadEntry() {
	host := map[string]bool{}
	for _, path := range r.engine.BoundPackages() {
		host[path] = true
	}
	host[taskPkgPath] = true
	host[taskPkgMod] = true
	files := make([]any, 0, len(r.scans))
	for _, scan := range r.scans {
		imports := make([]any, 0, len(scan.Imports))
		for _, path := range scan.Imports {
			resolution := "source-or-unknown"
			if host[path] {
				resolution = "host-bound"
			}
			imports = append(imports, map[string]any{"path": path, "resolution": resolution})
		}
		files = append(files, map[string]any{
			"file":             filepath.ToSlash(scan.Path),
			"declared_imports": imports,
		})
	}
	r.emitter.Emit("load.entry", map[string]any{
		"mode":  "explicit-file-set",
		"files": files,
	})
}

func (r *Runner) RunTasks(ctx context.Context, specs []TaskSpec) error {
	for _, spec := range specs {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := r.RunTask(ctx, spec); err != nil {
			return err
		}
	}
	return nil
}

type TaskSpec struct {
	Name string   `json:"name"`
	Args []string `json:"args"`
}

func (r *Runner) CommandCount() int {
	if r.commandCtrl == nil {
		return 0
	}
	return r.commandCtrl.Count()
}

func (r *Runner) RunCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.runCount
}

func (r *Runner) RunTask(ctx context.Context, spec TaskSpec) error {
	info, ok := r.tasks[spec.Name]
	if !ok {
		return fmt.Errorf("no task %q (run list to inspect tasks)", spec.Name)
	}
	if len(spec.Args) != len(info.Params) {
		return fmt.Errorf("task %s takes %d args (%v), got %d", spec.Name, len(info.Params), info.Params, len(spec.Args))
	}
	spanID := r.emitter.NewSpanID()
	r.mu.Lock()
	r.runCount++
	r.mu.Unlock()
	r.setCurrent(invocation{spanID: spanID, task: spec.Name})
	defer r.clearCurrent()
	start := time.Now()
	r.emitter.EmitContext("task.start", spanID, "", spec.Name, map[string]any{
		"name":   spec.Name,
		"args":   spec.Args,
		"origin": "explicit",
	})
	argv := make([]runtime.Value, len(spec.Args))
	for i, a := range spec.Args {
		argv[i] = a
	}
	res, callErr := r.engine.RunFiles(ctx, r.files, spec.Name, argv...)
	err := callErr
	if err == nil {
		err = resultErr(res)
	}
	status := "ok"
	cancelled := isCancellation(ctx, err)
	if err != nil {
		status = "error"
	}
	if cancelled {
		status = "cancelled"
		if err == nil {
			err = ctx.Err()
		}
	}
	data := map[string]any{"status": status, "duration_ms": events.DurationMS(start)}
	if err != nil {
		kind := "task"
		if cancelled {
			kind = "cancellation"
		}
		for k, v := range events.ErrorData(kind, spec.Name, err) {
			data[k] = v
		}
	}
	r.emitter.EmitContext("task.end", spanID, "", spec.Name, data)
	return err
}

func (r *Runner) setCurrent(in invocation) {
	r.mu.Lock()
	r.current = in
	r.mu.Unlock()
}

func (r *Runner) clearCurrent() {
	r.mu.Lock()
	r.current = invocation{}
	r.mu.Unlock()
}

func (r *Runner) setTaskInvocation(t *runtime.Task, in invocation) {
	r.mu.Lock()
	r.invocations[t] = in
	r.mu.Unlock()
}

func (r *Runner) withInvocation(v runtime.VMCaller, in invocation, fn func() (runtime.Value, error)) (runtime.Value, error) {
	if t := v.Task(); t != nil {
		r.mu.Lock()
		prev, hadPrev := r.invocations[t]
		r.invocations[t] = in
		r.mu.Unlock()
		defer func() {
			r.mu.Lock()
			if hadPrev {
				r.invocations[t] = prev
			} else {
				delete(r.invocations, t)
			}
			r.mu.Unlock()
		}()
		return fn()
	}
	r.mu.Lock()
	prev := r.current
	r.current = in
	r.mu.Unlock()
	defer r.setCurrent(prev)
	return fn()
}

func (r *Runner) currentInvocation(v runtime.VMCaller) (spanID, taskName string) {
	r.mu.Lock()
	in := r.current
	if v != nil {
		if t := v.Task(); t != nil {
			if depIn, ok := r.invocations[t]; ok {
				in = depIn
			}
		}
	}
	r.mu.Unlock()
	return in.spanID, in.task
}

func isCancellation(ctx context.Context, err error) bool {
	if ctx != nil && ctx.Err() != nil {
		return true
	}
	return err != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded))
}
