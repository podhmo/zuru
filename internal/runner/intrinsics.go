package runner

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/podhmo/minigo/runtime"
)

const (
	taskPkgPath = "task"
	taskPkgMod  = "github.com/podhmo/zuru/task"
)

func (r *Runner) taskBinds() map[string]runtime.Value {
	return map[string]runtime.Value{
		"Deps":       &runtime.BuiltinFunc{Name: "task.Deps", Fn: r.deps},
		"SerialDeps": &runtime.BuiltinFunc{Name: "task.SerialDeps", Fn: r.serialDeps},
		"F": &runtime.BuiltinFunc{Name: "task.F", RetainsArgs: true, Fn: func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
			if len(args) == 0 {
				return nil, errors.New("task.F needs a task function")
			}
			return &runtime.GoValue{V: taskCall{fn: args[0], args: args[1:]}}, nil
		}},
		"Sh": &runtime.BuiltinFunc{Name: "task.Sh", Fn: func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
			if len(args) != 1 {
				return nil, argErr("task.Sh takes 1 arg, got %d", len(args))
			}
			cmdline, err := strArg("task.Sh", args, 0)
			if err != nil {
				return nil, err
			}
			return errOf(r.runHelperCommand(v, "", []string{"sh", "-c", cmdline}))
		}},
		"Run": &runtime.BuiltinFunc{Name: "task.Run", Fn: func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
			argv, err := strArgs("task.Run", args, 1)
			if err != nil {
				return nil, err
			}
			return errOf(r.runHelperCommand(v, "", argv))
		}},
		"RunIn": &runtime.BuiltinFunc{Name: "task.RunIn", Fn: func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
			if len(args) < 2 {
				return nil, argErr("task.RunIn needs at least 2 args, got %d", len(args))
			}
			dir, err := strArg("task.RunIn", args, 0)
			if err != nil {
				return nil, err
			}
			argv, err := strArgs("task.RunIn", args[1:], 2)
			if err != nil {
				return nil, err
			}
			return errOf(r.runHelperCommand(v, dir, argv))
		}},
		"Output": &runtime.BuiltinFunc{Name: "task.Output", Fn: func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
			argv, err := strArgs("task.Output", args, 1)
			if err != nil {
				return nil, err
			}
			out, err := r.outputHelperCommand(v, argv)
			return &runtime.Tuple{Elems: []runtime.Value{out, errValue(err)}}, nil
		}},
		"Target": &runtime.BuiltinFunc{Name: "task.Target", Fn: func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
			return r.target(args)
		}},
		"Log": &runtime.BuiltinFunc{Name: "task.Log", Fn: func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
			parts := make([]string, len(args))
			for i, a := range args {
				parts[i] = strOf(a)
			}
			spanID, taskName := r.currentInvocation(v)
			r.emitter.EmitContext("log", spanID, "", taskName, map[string]any{"level": "info", "message": strings.Join(parts, " ")})
			return runtime.NIL, nil
		}},
		"Env": &runtime.BuiltinFunc{Name: "task.Env", Fn: func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
			if len(args) != 1 {
				return nil, argErr("task.Env takes 1 arg, got %d", len(args))
			}
			name, err := strArg("task.Env", args, 0)
			if err != nil {
				return nil, err
			}
			return os.Getenv(name), nil
		}},
	}
}

func (r *Runner) runHelperCommand(v runtime.VMCaller, dir string, argv []string) error {
	if len(argv) == 0 {
		return argErr("command needs a name")
	}
	spanID, taskName := r.currentInvocation(v)
	cmd := r.commandCtrl.newObserved(argv, nil, invocation{spanID: spanID, task: taskName})
	cmd.Dir = dir
	cmd.Stdout = r.stdoutFacade
	cmd.Stderr = r.stderrFacade
	return cmd.Run()
}

func (r *Runner) outputHelperCommand(v runtime.VMCaller, argv []string) (string, error) {
	if len(argv) == 0 {
		return "", argErr("task.Output needs a name")
	}
	spanID, taskName := r.currentInvocation(v)
	cmd := r.commandCtrl.newObserved(argv, nil, invocation{spanID: spanID, task: taskName})
	cmd.Stderr = r.stderrFacade
	out, err := cmd.Output()
	return strings.TrimSuffix(string(out), "\n"), err
}

func notImplementedIntrinsic(name string) func(runtime.VMCaller, []runtime.Value) (runtime.Value, error) {
	return func(runtime.VMCaller, []runtime.Value) (runtime.Value, error) {
		return nil, fmt.Errorf("%s is not implemented in this zuru build", name)
	}
}

func (r *Runner) target(args []runtime.Value) (runtime.Value, error) {
	tp, err := strArg("task.Target", args, 0)
	if err != nil {
		return nil, err
	}
	deps, err := strArgs("task.Target", args[1:], 2)
	if err != nil {
		return nil, err
	}
	t := r.resolvePath(tp)
	st, err := os.Stat(t)
	if err != nil {
		if os.IsNotExist(err) {
			return &runtime.Tuple{Elems: []runtime.Value{false, runtime.NIL}}, nil
		}
		return &runtime.Tuple{Elems: []runtime.Value{false, &runtime.GoValue{V: err}}}, nil
	}
	mtime := st.ModTime()
	for _, dp := range deps {
		ds, err := os.Stat(r.resolvePath(dp))
		if err != nil {
			return &runtime.Tuple{Elems: []runtime.Value{false, &runtime.GoValue{V: err}}}, nil
		}
		if ds.ModTime().After(mtime) {
			return &runtime.Tuple{Elems: []runtime.Value{false, runtime.NIL}}, nil
		}
	}
	return &runtime.Tuple{Elems: []runtime.Value{true, runtime.NIL}}, nil
}

func (r *Runner) resolvePath(p string) string {
	if p == "" {
		return ""
	}
	trailingSeparator := strings.HasSuffix(p, string(filepath.Separator))
	if !filepath.IsAbs(p) {
		p = filepath.Join(r.dir, p)
	}
	p = filepath.Clean(p)
	if trailingSeparator && p != string(filepath.Separator) {
		p += string(filepath.Separator)
	}
	return p
}
