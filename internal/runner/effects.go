package runner

import (
	"fmt"
	"time"

	"github.com/podhmo/minigo/runtime"
	"github.com/podhmo/zuru/internal/events"
)

func (r *Runner) installEffectBoundary() error {
	ospkg := r.engine.BoundOf("os")
	if ospkg == nil {
		return fmt.Errorf("minigo host package os is not bound")
	}
	ospkg.Globals.Set("Stdout", &runtime.GoValue{V: r.stdoutFacade})
	ospkg.Globals.Set("Stderr", &runtime.GoValue{V: r.stderrFacade})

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

	if r.dryRun {
		r.installDryRunOSMutators(ospkg)
	}
	return nil
}

func (r *Runner) installDryRunOSMutators(ospkg *runtime.Package) {
	set := func(name string, fn func(runtime.VMCaller, []runtime.Value) (runtime.Value, error)) {
		ospkg.Globals.Set(name, &runtime.BuiltinFunc{Name: "os." + name, Fn: fn})
	}
	set("WriteFile", func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
		if len(args) != 3 {
			return nil, argErr("os.WriteFile needs 3 args, got %d", len(args))
		}
		path, err := strArg("os.WriteFile", args, 0)
		if err != nil {
			return nil, err
		}
		if _, err := runtimeBytes(args[1]); err != nil {
			return nil, err
		}
		if _, err := runtimeInt(args[2]); err != nil {
			return nil, err
		}
		r.skipFileEffect(v, "writefile", path)
		return errOf(nil)
	})
	mkdir := func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
		if len(args) != 2 {
			return nil, argErr("os.Mkdir needs 2 args, got %d", len(args))
		}
		path, err := strArg("os.Mkdir", args, 0)
		if err != nil {
			return nil, err
		}
		if _, err := runtimeInt(args[1]); err != nil {
			return nil, err
		}
		r.skipFileEffect(v, "mkdir", path)
		return errOf(nil)
	}
	set("Mkdir", mkdir)
	set("MkdirAll", func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
		if len(args) != 2 {
			return nil, argErr("os.MkdirAll needs 2 args, got %d", len(args))
		}
		path, err := strArg("os.MkdirAll", args, 0)
		if err != nil {
			return nil, err
		}
		if _, err := runtimeInt(args[1]); err != nil {
			return nil, err
		}
		r.skipFileEffect(v, "mkdirall", path)
		return errOf(nil)
	})
	remove := func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
		if len(args) != 1 {
			return nil, argErr("os.Remove needs 1 arg, got %d", len(args))
		}
		path, err := strArg("os.Remove", args, 0)
		if err != nil {
			return nil, err
		}
		r.skipFileEffect(v, "remove", path)
		return errOf(nil)
	}
	set("Remove", remove)
	set("RemoveAll", func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
		if len(args) != 1 {
			return nil, argErr("os.RemoveAll needs 1 arg, got %d", len(args))
		}
		path, err := strArg("os.RemoveAll", args, 0)
		if err != nil {
			return nil, err
		}
		r.skipFileEffect(v, "removeall", path)
		return errOf(nil)
	})
	set("Rename", func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
		if len(args) != 2 {
			return nil, argErr("os.Rename needs 2 args, got %d", len(args))
		}
		oldp, err := strArg("os.Rename", args, 0)
		if err != nil {
			return nil, err
		}
		newp, err := strArg("os.Rename", args, 1)
		if err != nil {
			return nil, err
		}
		r.skipFileEffect(v, "rename", oldp+" -> "+newp)
		return errOf(nil)
	})
	set("Truncate", func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
		if len(args) != 2 {
			return nil, argErr("os.Truncate needs 2 args, got %d", len(args))
		}
		path, err := strArg("os.Truncate", args, 0)
		if err != nil {
			return nil, err
		}
		if _, err := runtimeInt(args[1]); err != nil {
			return nil, err
		}
		r.skipFileEffect(v, "truncate", path)
		return errOf(nil)
	})
}

func (r *Runner) skipFileEffect(v runtime.VMCaller, op, path string) {
	spanID, taskName := r.currentInvocation(v)
	effectSpan := r.emitter.NewSpanID()
	start := time.Now()
	r.emitter.EmitContext("effect.start", effectSpan, spanID, taskName, map[string]any{
		"op":      op,
		"path":    path,
		"dry_run": true,
	})
	r.emitter.EmitContext("effect.end", effectSpan, spanID, taskName, map[string]any{
		"status":      "skipped",
		"duration_ms": events.DurationMS(start),
	})
}
