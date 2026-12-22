package runner

import (
	"context"
	"errors"
	"fmt"
	"maps"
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
	TraceEffects   bool
	RecordCommands string
	ReplayCommands string
}

type Runner struct {
	engine          *minigo.Engine
	emitter         *events.Emitter
	ctx             context.Context
	files           []string
	dir             string
	scans           []fileScan
	declaredClosure map[string]string
	tasks           map[string]TaskInfo
	dryRun          bool
	traceEffects    bool
	runCount        int
	commandCtrl     *commandController
	stdoutFacade    *outputFacade
	stderrFacade    *outputFacade

	mu          sync.Mutex
	current     invocation
	invocations map[*runtime.Task]invocation
	depStates   map[string]*depState
	waits       map[*runtime.Task]*depState
	exitMu      sync.Mutex
	exitScope   *exitScope
}

type invocation struct {
	spanID string
	task   string
	parent string
	key    string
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
	scriptOutput := events.Writer{Emitter: emitter, Stream: "stdout"}
	baseEngine := minigo.NewEngine(dir,
		minigo.WithWorkingDir(dir),
		minigo.WithOutput(&scriptOutput),
	)
	bound := map[string]bool{}
	for _, path := range baseEngine.BoundPackages() {
		bound[path] = true
	}
	bound[taskPkgPath] = true
	bound[taskPkgMod] = true
	declaredClosure := scanDeclaredClosure(absFiles, inner, bound)
	tracer := &tracingResolver{inner: inner, emitter: emitter, declared: declaredClosure}
	r := &Runner{
		emitter:         emitter,
		ctx:             ctx,
		files:           absFiles,
		dir:             dir,
		scans:           scans,
		declaredClosure: declaredClosure,
		tasks:           map[string]TaskInfo{},
		dryRun:          cfg.DryRun,
		traceEffects:    cfg.TraceEffects,
		depStates:       map[string]*depState{},
		waits:           map[*runtime.Task]*depState{},
		invocations:     map[*runtime.Task]invocation{},
	}
	scriptOutput.TaskContext = r.outputContext
	r.engine = baseEngine.WithResolver(tracer)
	r.stdoutFacade = newOutputFacade(os.Stdout, emitter, "stdout", r.outputContext)
	r.stderrFacade = newOutputFacade(os.Stderr, emitter, "stderr", r.outputContext)
	var recorder *commandRecorder
	var replayer *commandReplayer
	if cfg.RecordCommands != "" && cfg.ReplayCommands != "" {
		return nil, fmt.Errorf("--record-commands and --replay-commands cannot be combined")
	}
	if cfg.RecordCommands != "" {
		var err error
		recorder, err = newCommandRecorder(cfg.RecordCommands, dir)
		if err != nil {
			return nil, err
		}
	}
	if cfg.ReplayCommands != "" {
		var err error
		replayer, err = newCommandReplayer(cfg.ReplayCommands, dir)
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
	if err := r.commandCtrl.replayer.ValidateConsumed(); err != nil {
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

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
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
			} else if r.declaredClosure[path] == "user-source" {
				resolution = "user-source"
			}
			imports = append(imports, map[string]any{"path": path, "resolution": resolution})
		}
		files = append(files, map[string]any{
			"file":             filepath.ToSlash(scan.Path),
			"declared_imports": imports,
		})
	}
	closure := make([]any, 0, len(r.declaredClosure))
	for _, path := range sortedKeys(r.declaredClosure) {
		closure = append(closure, map[string]any{"path": path, "resolution": r.declaredClosure[path], "best_effort": true})
	}
	r.emitter.Emit("load.entry", map[string]any{
		"mode":                    "explicit-file-set",
		"files":                   files,
		"declared_import_closure": closure,
	})
}

func (r *Runner) ValidateTasks(specs []TaskSpec) error {
	for _, spec := range specs {
		info, ok := r.tasks[spec.Name]
		if !ok {
			return usageErrorf("no task %q (run list to inspect tasks)", spec.Name)
		}
		if _, err := buildTaskArgs(spec, info); err != nil {
			return err
		}
	}
	return nil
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
	Name       string         `json:"name"`
	Args       []any          `json:"args,omitempty"`
	Params     map[string]any `json:"params,omitempty"`
	HasParams  bool           `json:"-"`
	Positional bool           `json:"-"`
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
		return usageErrorf("no task %q (run list to inspect tasks)", spec.Name)
	}
	argv, err := buildTaskArgs(spec, info)
	if err != nil {
		return err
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
		"args":   eventArgs(argv),
		"origin": "explicit",
	})
	exitScope := r.beginExitScope()
	res, callErr := r.engine.RunFiles(ctx, r.files, spec.Name, argv...)
	r.endExitScope(exitScope)
	err = callErr
	defaultKind := "load"
	if err == nil {
		err = resultErr(res)
		defaultKind = "task"
	}
	if obs, ok := exitScope.request(); ok {
		if _, ok := errors.AsType[*exitError](err); !ok {
			err = newExitError(obs.code)
		}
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
	kind, trapCode := "", ""
	if err != nil {
		kind, trapCode = ClassifyError(ctx, err, defaultKind)
		maps.Copy(data, events.ErrorDataWithTrap(kind, spec.Name, err, trapCode))
	}
	r.emitter.EmitContext("task.end", spanID, "", spec.Name, data)
	if err != nil {
		return &classifiedError{kind: kind, trapCode: trapCode, err: err}
	}
	return nil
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

func (r *Runner) outputContext(t *runtime.Task) (spanID, parentSpanID, taskName string) {
	r.mu.Lock()
	in := r.current
	for cur := t; cur != nil; cur = cur.Parent {
		if depIn, ok := r.invocations[cur]; ok {
			in = depIn
			break
		}
	}
	r.mu.Unlock()
	return in.spanID, in.parent, in.task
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
