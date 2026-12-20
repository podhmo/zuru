package runner

import (
	"fmt"
	"io/fs"
	"os"
	"time"

	"github.com/podhmo/minigo/runtime"
	"github.com/podhmo/zuru/internal/events"
)

const selectedOSEffectCoverage = "selected-os-package-mutators"

func (r *Runner) installEffectBoundary() error {
	ospkg := r.engine.BoundOf("os")
	if ospkg == nil {
		return fmt.Errorf("minigo host package os is not bound")
	}
	ospkg.Globals.Set("Stdout", &runtime.GoValue{V: r.stdoutFacade})
	ospkg.Globals.Set("Stderr", &runtime.GoValue{V: r.stderrFacade})
	originalExit, ok := ospkg.Globals.Get("Exit")
	if !ok {
		return fmt.Errorf("minigo host package os does not expose Exit")
	}
	originalExitFn, ok := originalExit.(*runtime.BuiltinFunc)
	if !ok {
		return fmt.Errorf("minigo host os.Exit has unexpected type %T", originalExit)
	}
	ospkg.Globals.Set("Exit", &runtime.BuiltinFunc{Name: "os.Exit", Fn: func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
		if len(args) != 1 {
			return nil, argErr("os.Exit needs 1 arg, got %d", len(args))
		}
		code, err := runtimeInt(args[0])
		if err != nil {
			return nil, argErr("os.Exit arg 1 must be an int-compatible exit code")
		}
		var spanID, taskName string
		if v != nil {
			spanID, _, taskName = r.outputContext(v.Task())
		} else {
			spanID, taskName = r.currentInvocation(v)
		}
		r.noteExitRequest(int(code), spanID, taskName)
		return originalExitFn.Fn(v, args)
	}})

	execpkg := r.engine.BoundOf("os/exec")
	if execpkg == nil {
		return fmt.Errorf("minigo host package os/exec is not bound")
	}
	execpkg.Globals.Set("Command", &runtime.BuiltinFunc{Name: "exec.Command", Fn: func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
		argv, err := runtimeStrings(args)
		if err != nil {
			return nil, err
		}
		if len(argv) == 0 {
			return nil, fmt.Errorf("exec.Command needs a name")
		}
		spanID, taskName := r.currentInvocation(v)
		cmd := r.commandCtrl.newObserved(argv, nil, invocation{spanID: spanID, task: taskName})
		return &runtime.GoValue{V: cmd}, nil
	}})
	execpkg.Globals.Set("CommandContext", &runtime.BuiltinFunc{Name: "exec.CommandContext", Fn: func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
		if len(args) < 2 {
			return nil, fmt.Errorf("exec.CommandContext needs a context and a name")
		}
		ctx, err := runtimeContext(args[0])
		if err != nil {
			return nil, err
		}
		argv, err := runtimeStrings(args[1:])
		if err != nil {
			return nil, err
		}
		if len(argv) == 0 {
			return nil, fmt.Errorf("exec.CommandContext needs a name")
		}
		spanID, taskName := r.currentInvocation(v)
		cmd := r.commandCtrl.newObserved(argv, ctx, invocation{spanID: spanID, task: taskName})
		return &runtime.GoValue{V: cmd}, nil
	}})

	if err := r.installOSMutators(ospkg); err != nil {
		return err
	}
	return nil
}

type effectObservation struct {
	enabled bool
	spanID  string
	parent  string
	task    string
	op      string
	start   time.Time
}

func (r *Runner) effectsTraced() bool {
	return r.dryRun || r.traceEffects
}

func (r *Runner) beginEffect(v runtime.VMCaller, op, target string, dryRun bool) effectObservation {
	if !r.effectsTraced() {
		return effectObservation{}
	}
	spanID, taskName := r.currentInvocation(v)
	effectSpan := r.emitter.NewSpanID()
	obs := effectObservation{enabled: true, spanID: effectSpan, parent: spanID, task: taskName, op: op, start: time.Now()}
	r.emitter.EmitContext("effect.start", effectSpan, spanID, taskName, map[string]any{
		"op":       op,
		"path":     target,
		"dry_run":  dryRun,
		"coverage": selectedOSEffectCoverage,
	})
	return obs
}

func (o effectObservation) finish(r *Runner, status string, err error) {
	if !o.enabled {
		return
	}
	data := map[string]any{
		"status":      status,
		"duration_ms": events.DurationMS(o.start),
		"coverage":    selectedOSEffectCoverage,
	}
	if err != nil {
		for k, v := range events.ErrorDataWithTrap("effect", o.op, err, "") {
			data[k] = v
		}
	}
	r.emitter.EmitContext("effect.end", o.spanID, o.parent, o.task, data)
}

func effectErrorf(op, format string, args ...any) error {
	return &effectError{op: op, err: fmt.Errorf(format, args...)}
}

func wrapEffectError(op string, err error) error {
	if err == nil {
		return nil
	}
	if _, ok := err.(*effectError); ok {
		return err
	}
	return &effectError{op: op, err: err}
}

func (r *Runner) skipEffect(v runtime.VMCaller, op, target string) {
	obs := r.beginEffect(v, op, target, true)
	obs.finish(r, "skipped", nil)
}

func (r *Runner) unsupportedDryRunEffect(v runtime.VMCaller, op, target, api string) error {
	err := effectErrorf(op, "dry-run does not support returned-handle or generated-path effect API %s", api)
	obs := r.beginEffect(v, op, target, true)
	obs.finish(r, "unsupported", err)
	return err
}

func tupleWithError(value runtime.Value, err error) runtime.Value {
	return &runtime.Tuple{Elems: []runtime.Value{value, errValue(err)}}
}

func packageBuiltin(ospkg *runtime.Package, name string) (*runtime.BuiltinFunc, error) {
	value, ok := ospkg.Globals.Get(name)
	if !ok {
		return nil, fmt.Errorf("minigo host package os does not expose %s", name)
	}
	fn, ok := value.(*runtime.BuiltinFunc)
	if !ok {
		return nil, fmt.Errorf("minigo host os.%s has unexpected type %T", name, value)
	}
	return fn, nil
}

func wrapResultError(result runtime.Value, err error) runtime.Value {
	if tuple, ok := result.(*runtime.Tuple); ok && len(tuple.Elems) > 0 {
		elems := append([]runtime.Value(nil), tuple.Elems...)
		elems[len(elems)-1] = errValue(err)
		return &runtime.Tuple{Elems: elems}
	}
	return errValue(err)
}

func (r *Runner) performBuiltinEffect(v runtime.VMCaller, op, target string, fn *runtime.BuiltinFunc, args []runtime.Value) (runtime.Value, error) {
	obs := r.beginEffect(v, op, target, false)
	result, callErr := fn.Fn(v, args)
	err := callErr
	if err == nil {
		err = resultErr(result)
	}
	status := "ok"
	if err != nil {
		status = "error"
	}
	obs.finish(r, status, err)
	if callErr != nil {
		return nil, wrapEffectError(op, callErr)
	}
	if err != nil {
		result = wrapResultError(result, wrapEffectError(op, err))
	}
	return result, nil
}

func (r *Runner) installOSMutators(ospkg *runtime.Package) error {
	names := []string{
		"Chmod", "Link", "Mkdir", "MkdirAll", "Remove", "RemoveAll", "Rename", "Symlink", "WriteFile",
		"Create", "CreateTemp", "MkdirTemp", "OpenFile",
		"Clearenv", "Setenv", "Unsetenv",
	}
	originals := map[string]*runtime.BuiltinFunc{}
	for _, name := range names {
		fn, err := packageBuiltin(ospkg, name)
		if err != nil {
			return err
		}
		originals[name] = fn
	}

	set := func(name string, fn func(runtime.VMCaller, []runtime.Value) (runtime.Value, error)) {
		ospkg.Globals.Set(name, &runtime.BuiltinFunc{Name: "os." + name, Fn: fn})
	}
	pathArg := func(label string) func([]runtime.Value) (string, error) {
		return func(args []runtime.Value) (string, error) { return strArg(label, args, 0) }
	}
	effect := func(name, op string, arity int, target func([]runtime.Value) (string, error)) {
		set(name, func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
			if len(args) != arity {
				return nil, argErr("os.%s needs %d args, got %d", name, arity, len(args))
			}
			t, err := target(args)
			if err != nil {
				return nil, err
			}
			if r.dryRun {
				r.skipEffect(v, op, t)
				return runtime.NIL, nil
			}
			return r.performBuiltinEffect(v, op, t, originals[name], args)
		})
	}
	returningValue := func(name, op string, arity int, target func([]runtime.Value) (string, error)) {
		set(name, func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
			if len(args) != arity {
				return nil, argErr("os.%s needs %d args, got %d", name, arity, len(args))
			}
			t, err := target(args)
			if err != nil {
				return nil, err
			}
			if r.dryRun {
				err := r.unsupportedDryRunEffect(v, op, t, "os."+name)
				return tupleWithError(runtime.NIL, err), nil
			}
			return r.performBuiltinEffect(v, op, t, originals[name], args)
		})
	}
	twoPathTarget := func(label string) func([]runtime.Value) (string, error) {
		return func(args []runtime.Value) (string, error) {
			oldp, err := strArg(label, args, 0)
			if err != nil {
				return "", err
			}
			newp, err := strArg(label, args, 1)
			return oldp + " -> " + newp, err
		}
	}
	tempTarget := func(label string) func([]runtime.Value) (string, error) {
		return func(args []runtime.Value) (string, error) {
			dir, err := strArg(label, args, 0)
			if err != nil {
				return "", err
			}
			pattern, err := strArg(label, args, 1)
			if err != nil {
				return "", err
			}
			return filepathJoinTarget(dir, pattern), nil
		}
	}

	effect("Chmod", "chmod", 2, pathArg("os.Chmod"))
	effect("Link", "link", 2, twoPathTarget("os.Link"))
	effect("Mkdir", "mkdir", 2, pathArg("os.Mkdir"))
	effect("MkdirAll", "mkdirall", 2, pathArg("os.MkdirAll"))
	effect("Remove", "remove", 1, pathArg("os.Remove"))
	effect("RemoveAll", "removeall", 1, pathArg("os.RemoveAll"))
	effect("Rename", "rename", 2, twoPathTarget("os.Rename"))
	effect("Symlink", "symlink", 2, twoPathTarget("os.Symlink"))
	set("Truncate", func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
		if len(args) != 2 {
			return nil, argErr("os.Truncate needs 2 args, got %d", len(args))
		}
		path, err := strArg("os.Truncate", args, 0)
		if err != nil {
			return nil, err
		}
		size, err := runtimeInt(args[1])
		if err != nil {
			return nil, argErr("os.Truncate arg 2 must be an int64-compatible size")
		}
		if r.dryRun {
			r.skipEffect(v, "truncate", path)
			return runtime.NIL, nil
		}
		// minigo's os.Truncate currently narrows the size through host int;
		// keep the conversion width-correct here until that upstream bug is fixed.
		obs := r.beginEffect(v, "truncate", path, false)
		err = os.Truncate(r.resolvePath(path), size)
		if pe, ok := err.(*fs.PathError); ok {
			pe.Path = path
		}
		status := "ok"
		if err != nil {
			status = "error"
		}
		obs.finish(r, status, err)
		return errValue(wrapEffectError("truncate", err)), nil
	})
	effect("WriteFile", "writefile", 3, pathArg("os.WriteFile"))

	returningValue("Create", "create", 1, pathArg("os.Create"))
	returningValue("CreateTemp", "createtemp", 2, tempTarget("os.CreateTemp"))
	returningValue("MkdirTemp", "mkdirtemp", 2, tempTarget("os.MkdirTemp"))
	returningValue("OpenFile", "openfile", 3, pathArg("os.OpenFile"))

	set("Chdir", func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
		if len(args) != 1 {
			return nil, argErr("os.Chdir needs 1 args, got %d", len(args))
		}
		path, err := strArg("os.Chdir", args, 0)
		if err != nil {
			return nil, err
		}
		err = effectErrorf("chdir", "os.Chdir is unsupported because zuru fixes the virtual working directory to the Taskfile directory")
		obs := r.beginEffect(v, "chdir", path, r.dryRun)
		obs.finish(r, "unsupported", err)
		return errValue(err), nil
	})
	effect("Clearenv", "clearenv", 0, func([]runtime.Value) (string, error) { return "", nil })
	effect("Setenv", "setenv", 2, pathArg("os.Setenv"))
	effect("Unsetenv", "unsetenv", 1, pathArg("os.Unsetenv"))
	return nil
}

func filepathJoinTarget(dir, pattern string) string {
	if dir == "" {
		return pattern
	}
	return dir + "/" + pattern
}
