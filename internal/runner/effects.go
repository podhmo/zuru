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

	r.installOSMutators(ospkg)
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

func (r *Runner) performEffect(v runtime.VMCaller, op, target string, fn func() error) error {
	obs := r.beginEffect(v, op, target, false)
	err := fn()
	status := "ok"
	if err != nil {
		status = "error"
	}
	obs.finish(r, status, err)
	return wrapEffectError(op, err)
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

func goValueOrNil(v any) runtime.Value {
	if v == nil {
		return runtime.NIL
	}
	return &runtime.GoValue{V: v}
}

func modeArg(label string, args []runtime.Value, i int) (fs.FileMode, error) {
	n, err := runtimeInt(args[i])
	if err != nil {
		return 0, argErr("%s arg %d must be a FileMode-compatible int", label, i+1)
	}
	return fs.FileMode(n), nil
}

func (r *Runner) installOSMutators(ospkg *runtime.Package) {
	set := func(name string, fn func(runtime.VMCaller, []runtime.Value) (runtime.Value, error)) {
		ospkg.Globals.Set(name, &runtime.BuiltinFunc{Name: "os." + name, Fn: fn})
	}
	errorOnly := func(name, op string, arity int, target func([]runtime.Value) (string, error), call func([]runtime.Value) error) {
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
			return errValue(r.performEffect(v, op, t, func() error { return call(args) })), nil
		})
	}
	pathArg := func(label string) func([]runtime.Value) (string, error) {
		return func(args []runtime.Value) (string, error) { return strArg(label, args, 0) }
	}

	errorOnly("Chmod", "chmod", 2, pathArg("os.Chmod"), func(args []runtime.Value) error {
		path, _ := strArg("os.Chmod", args, 0)
		mode, err := modeArg("os.Chmod", args, 1)
		if err != nil {
			return err
		}
		return os.Chmod(r.resolvePath(path), mode)
	})
	errorOnly("Link", "link", 2, func(args []runtime.Value) (string, error) {
		oldp, err := strArg("os.Link", args, 0)
		if err != nil {
			return "", err
		}
		newp, err := strArg("os.Link", args, 1)
		return oldp + " -> " + newp, err
	}, func(args []runtime.Value) error {
		oldp, _ := strArg("os.Link", args, 0)
		newp, _ := strArg("os.Link", args, 1)
		return os.Link(r.resolvePath(oldp), r.resolvePath(newp))
	})
	errorOnly("Mkdir", "mkdir", 2, pathArg("os.Mkdir"), func(args []runtime.Value) error {
		path, _ := strArg("os.Mkdir", args, 0)
		mode, err := modeArg("os.Mkdir", args, 1)
		if err != nil {
			return err
		}
		return os.Mkdir(r.resolvePath(path), mode)
	})
	errorOnly("MkdirAll", "mkdirall", 2, pathArg("os.MkdirAll"), func(args []runtime.Value) error {
		path, _ := strArg("os.MkdirAll", args, 0)
		mode, err := modeArg("os.MkdirAll", args, 1)
		if err != nil {
			return err
		}
		return os.MkdirAll(r.resolvePath(path), mode)
	})
	errorOnly("Remove", "remove", 1, pathArg("os.Remove"), func(args []runtime.Value) error {
		path, _ := strArg("os.Remove", args, 0)
		return os.Remove(r.resolvePath(path))
	})
	errorOnly("RemoveAll", "removeall", 1, pathArg("os.RemoveAll"), func(args []runtime.Value) error {
		path, _ := strArg("os.RemoveAll", args, 0)
		return os.RemoveAll(r.resolvePath(path))
	})
	errorOnly("Rename", "rename", 2, func(args []runtime.Value) (string, error) {
		oldp, err := strArg("os.Rename", args, 0)
		if err != nil {
			return "", err
		}
		newp, err := strArg("os.Rename", args, 1)
		return oldp + " -> " + newp, err
	}, func(args []runtime.Value) error {
		oldp, _ := strArg("os.Rename", args, 0)
		newp, _ := strArg("os.Rename", args, 1)
		return os.Rename(r.resolvePath(oldp), r.resolvePath(newp))
	})
	errorOnly("Symlink", "symlink", 2, func(args []runtime.Value) (string, error) {
		oldp, err := strArg("os.Symlink", args, 0)
		if err != nil {
			return "", err
		}
		newp, err := strArg("os.Symlink", args, 1)
		return oldp + " -> " + newp, err
	}, func(args []runtime.Value) error {
		oldp, _ := strArg("os.Symlink", args, 0)
		newp, _ := strArg("os.Symlink", args, 1)
		return os.Symlink(oldp, r.resolvePath(newp))
	})
	errorOnly("Truncate", "truncate", 2, pathArg("os.Truncate"), func(args []runtime.Value) error {
		path, _ := strArg("os.Truncate", args, 0)
		size, err := runtimeInt(args[1])
		if err != nil {
			return err
		}
		return os.Truncate(r.resolvePath(path), size)
	})
	errorOnly("WriteFile", "writefile", 3, pathArg("os.WriteFile"), func(args []runtime.Value) error {
		path, _ := strArg("os.WriteFile", args, 0)
		data, err := runtimeBytes(args[1])
		if err != nil {
			return err
		}
		mode, err := modeArg("os.WriteFile", args, 2)
		if err != nil {
			return err
		}
		return os.WriteFile(r.resolvePath(path), data, mode)
	})

	set("Create", func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
		if len(args) != 1 {
			return nil, argErr("os.Create needs 1 arg, got %d", len(args))
		}
		path, err := strArg("os.Create", args, 0)
		if err != nil {
			return nil, err
		}
		if r.dryRun {
			err := r.unsupportedDryRunEffect(v, "create", path, "os.Create")
			return tupleWithError(runtime.NIL, err), nil
		}
		var f *os.File
		err = r.performEffect(v, "create", path, func() error {
			var err error
			f, err = os.Create(r.resolvePath(path))
			return err
		})
		return tupleWithError(goValueOrNil(f), err), nil
	})
	set("CreateTemp", func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
		if len(args) != 2 {
			return nil, argErr("os.CreateTemp needs 2 args, got %d", len(args))
		}
		dir, err := strArg("os.CreateTemp", args, 0)
		if err != nil {
			return nil, err
		}
		pattern, err := strArg("os.CreateTemp", args, 1)
		if err != nil {
			return nil, err
		}
		target := filepathJoinTarget(dir, pattern)
		if r.dryRun {
			err := r.unsupportedDryRunEffect(v, "createtemp", target, "os.CreateTemp")
			return tupleWithError(runtime.NIL, err), nil
		}
		var f *os.File
		err = r.performEffect(v, "createtemp", target, func() error {
			var err error
			f, err = os.CreateTemp(resolveOptionalDir(r, dir), pattern)
			return err
		})
		return tupleWithError(goValueOrNil(f), err), nil
	})
	set("MkdirTemp", func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
		if len(args) != 2 {
			return nil, argErr("os.MkdirTemp needs 2 args, got %d", len(args))
		}
		dir, err := strArg("os.MkdirTemp", args, 0)
		if err != nil {
			return nil, err
		}
		pattern, err := strArg("os.MkdirTemp", args, 1)
		if err != nil {
			return nil, err
		}
		target := filepathJoinTarget(dir, pattern)
		if r.dryRun {
			err := r.unsupportedDryRunEffect(v, "mkdirtemp", target, "os.MkdirTemp")
			return tupleWithError(runtime.NIL, err), nil
		}
		var path string
		err = r.performEffect(v, "mkdirtemp", target, func() error {
			var err error
			path, err = os.MkdirTemp(resolveOptionalDir(r, dir), pattern)
			return err
		})
		return tupleWithError(path, err), nil
	})
	set("OpenFile", func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
		if len(args) != 3 {
			return nil, argErr("os.OpenFile needs 3 args, got %d", len(args))
		}
		path, err := strArg("os.OpenFile", args, 0)
		if err != nil {
			return nil, err
		}
		if r.dryRun {
			err := r.unsupportedDryRunEffect(v, "openfile", path, "os.OpenFile")
			return tupleWithError(runtime.NIL, err), nil
		}
		flag, convErr := runtimeInt(args[1])
		if convErr != nil {
			return nil, argErr("os.OpenFile arg 2 must be an int flag")
		}
		mode, convErr := modeArg("os.OpenFile", args, 2)
		if convErr != nil {
			return nil, convErr
		}
		var f *os.File
		err = r.performEffect(v, "openfile", path, func() error {
			var err error
			f, err = os.OpenFile(r.resolvePath(path), int(flag), mode)
			return err
		})
		return tupleWithError(goValueOrNil(f), err), nil
	})

	set("Chdir", func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
		if len(args) != 1 {
			return nil, argErr("os.Chdir needs 1 arg, got %d", len(args))
		}
		path, err := strArg("os.Chdir", args, 0)
		if err != nil {
			return nil, err
		}
		if r.dryRun {
			r.skipEffect(v, "chdir", path)
			return runtime.NIL, nil
		}
		return errValue(r.performEffect(v, "chdir", path, func() error { return os.Chdir(r.resolvePath(path)) })), nil
	})
	set("Clearenv", func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
		if len(args) != 0 {
			return nil, argErr("os.Clearenv needs 0 args, got %d", len(args))
		}
		if r.dryRun {
			r.skipEffect(v, "clearenv", "")
			return runtime.NIL, nil
		}
		return errValue(r.performEffect(v, "clearenv", "", func() error { os.Clearenv(); return nil })), nil
	})
	set("Setenv", func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
		if len(args) != 2 {
			return nil, argErr("os.Setenv needs 2 args, got %d", len(args))
		}
		key, err := strArg("os.Setenv", args, 0)
		if err != nil {
			return nil, err
		}
		value, err := strArg("os.Setenv", args, 1)
		if err != nil {
			return nil, err
		}
		if r.dryRun {
			r.skipEffect(v, "setenv", key)
			return runtime.NIL, nil
		}
		return errValue(r.performEffect(v, "setenv", key, func() error { return os.Setenv(key, value) })), nil
	})
	set("Unsetenv", func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
		if len(args) != 1 {
			return nil, argErr("os.Unsetenv needs 1 arg, got %d", len(args))
		}
		key, err := strArg("os.Unsetenv", args, 0)
		if err != nil {
			return nil, err
		}
		if r.dryRun {
			r.skipEffect(v, "unsetenv", key)
			return runtime.NIL, nil
		}
		return errValue(r.performEffect(v, "unsetenv", key, func() error { return os.Unsetenv(key) })), nil
	})
}

func resolveOptionalDir(r *Runner, dir string) string {
	if dir == "" {
		return ""
	}
	return r.resolvePath(dir)
}

func filepathJoinTarget(dir, pattern string) string {
	if dir == "" {
		return pattern
	}
	return dir + "/" + pattern
}
