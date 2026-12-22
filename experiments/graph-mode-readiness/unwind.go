package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/podhmo/minigo"
	"github.com/podhmo/minigo/runtime"
)

var errGraphUnwind = errors.New("graph unwind after first dependency declaration")

const unwindFixture = `package main

import "github.com/podhmo/zuru/task"

// Setup is a dependency with distinguishable bound arguments.
func Setup(name string, n int) error {
	task.Log("setup", name, n)
	return nil
}

// Base is a simple dependency.
func Base() error { return nil }

// Repeated declares distinct invocations in two leading declarations.
func Repeated() error {
	task.Deps(task.F(Setup, "first", 1))
	task.Deps(task.F(Setup, "second", 2))
	return nil
}

// Mid has a nested dependency.
func Mid() error {
	task.Deps(task.F(Setup, "nested", 6))
	return nil
}

// Nested reaches Setup only through Mid.
func Nested() error {
	task.Deps(Mid)
	return nil
}

// Late declares another dependency after an effect.
func Late() error {
	task.Deps(Base)
	task.Sh("touch late-marker")
	task.Deps(task.F(Setup, "late", 3))
	return nil
}

// Conditional computes a task.F argument before the first declaration.
func Conditional(useGenerated bool) error {
	name := "static"
	if useGenerated {
		generated, _ := task.Output("echo", "generated")
		name = generated
	}
	task.Deps(task.F(Setup, name, 4))
	task.Deps(task.F(Setup, "after", 5))
	return nil
}
`

type unwindEdge struct {
	Parent     string   `json:"parent"`
	Dependency string   `json:"dependency"`
	Mode       string   `json:"mode"`
	Args       []string `json:"args"`
}

type unwindCaseResult struct {
	Case                      string       `json:"case"`
	NormalEdges               []unwindEdge `json:"normal_edges"`
	UnwindEdges               []unwindEdge `json:"unwind_edges"`
	DroppedEdges              []unwindEdge `json:"dropped_edges"`
	NormalEffects             []string     `json:"normal_effects,omitempty"`
	UnwindEffects             []string     `json:"unwind_effects,omitempty"`
	FirstDeclarationArgsKept  bool         `json:"first_declaration_args_kept"`
	UnwindStoppedAtFirstDeps  bool         `json:"unwind_stopped_at_first_deps"`
	UnwindDroppedRuntimeEdges bool         `json:"unwind_dropped_runtime_edges"`
	UnwindAvoidedLaterEffects bool         `json:"unwind_avoided_later_effects"`
}

type unwindHarness struct {
	unwind  bool
	edges   []unwindEdge
	effects []string
	stack   []string
	seen    map[string]bool
}

type unwindTaskCall struct {
	fn   runtime.Value
	args []runtime.Value
}

func measureUnwindPrototype() ([]unwindCaseResult, error) {
	dir, err := os.MkdirTemp("", "zuru-unwind-prototype-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	taskfile := filepath.Join(dir, "Taskfile.go")
	if err := os.WriteFile(taskfile, []byte(unwindFixture), 0644); err != nil {
		return nil, err
	}

	cases := []struct {
		name string
		task string
		args []runtime.Value
	}{
		{name: "repeated-leading-declarations", task: "Repeated"},
		{name: "nested-runtime-dependency", task: "Nested"},
		{name: "late-effect-then-declaration", task: "Late"},
		{name: "conditional-generated-argument", task: "Conditional", args: []runtime.Value{true}},
		{name: "conditional-static-argument", task: "Conditional", args: []runtime.Value{false}},
	}
	out := make([]unwindCaseResult, 0, len(cases))
	for _, tc := range cases {
		normal, normalErr := runUnwindHarness(taskfile, tc.task, tc.args, false)
		if normalErr != nil {
			return nil, fmt.Errorf("%s normal execution: %w", tc.name, normalErr)
		}
		unwound, unwindErr := runUnwindHarness(taskfile, tc.task, tc.args, true)
		stopped := errors.Is(unwindErr, errGraphUnwind)
		if unwindErr != nil && !stopped {
			return nil, fmt.Errorf("%s unwind execution: %w", tc.name, unwindErr)
		}
		dropped := subtractUnwindEdges(normal.edges, unwound.edges)
		result := unwindCaseResult{
			Case:                      tc.name,
			NormalEdges:               normal.edges,
			UnwindEdges:               unwound.edges,
			DroppedEdges:              dropped,
			NormalEffects:             normal.effects,
			UnwindEffects:             unwound.effects,
			UnwindStoppedAtFirstDeps:  stopped,
			UnwindDroppedRuntimeEdges: len(dropped) != 0,
			UnwindAvoidedLaterEffects: len(unwound.effects) < len(normal.effects),
		}
		if len(normal.edges) != 0 && len(unwound.edges) != 0 {
			result.FirstDeclarationArgsKept = unwindEdgeKey(normal.edges[0]) == unwindEdgeKey(unwound.edges[0])
		}
		out = append(out, result)
	}
	return out, nil
}

func runUnwindHarness(taskfile, taskName string, args []runtime.Value, unwind bool) (*unwindHarness, error) {
	h := &unwindHarness{
		unwind: unwind,
		seen:   map[string]bool{},
		stack:  []string{taskName},
	}
	dir := filepath.Dir(taskfile)
	engine := minigo.NewEngine(dir, minigo.WithWorkingDir(dir))
	binds := h.binds()
	for _, path := range []string{"task", "github.com/podhmo/zuru/task"} {
		engine.Bind(path, binds)
	}
	_, err := engine.RunFile(context.Background(), taskfile, taskName, args...)
	return h, err
}

func (h *unwindHarness) binds() map[string]runtime.Value {
	return map[string]runtime.Value{
		"Deps":       &runtime.BuiltinFunc{Name: "task.Deps", Fn: h.depsFn("parallel")},
		"SerialDeps": &runtime.BuiltinFunc{Name: "task.SerialDeps", Fn: h.depsFn("serial")},
		"F": &runtime.BuiltinFunc{Name: "task.F", RetainsArgs: true, Fn: func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
			if len(args) == 0 {
				return nil, errors.New("task.F needs a task function")
			}
			return &runtime.GoValue{V: unwindTaskCall{fn: args[0], args: args[1:]}}, nil
		}},
		"Log": &runtime.BuiltinFunc{Name: "task.Log", Fn: func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
			return runtime.NIL, nil
		}},
		"Sh": &runtime.BuiltinFunc{Name: "task.Sh", Fn: func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
			if len(args) != 1 {
				return nil, errors.New("task.Sh takes 1 arg")
			}
			h.effects = append(h.effects, unwindString(args[0]))
			return runtime.NIL, nil
		}},
		"Output": &runtime.BuiltinFunc{Name: "task.Output", Fn: func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
			h.effects = append(h.effects, "output:"+strings.Join(unwindStrings(args), " "))
			return &runtime.Tuple{Elems: []runtime.Value{"generated", runtime.NIL}}, nil
		}},
	}
}

func (h *unwindHarness) depsFn(mode string) func(runtime.VMCaller, []runtime.Value) (runtime.Value, error) {
	return func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
		parent := h.stack[len(h.stack)-1]
		type invocation struct {
			fn    runtime.Value
			args  []runtime.Value
			key   string
			label string
		}
		invocations := make([]invocation, 0, len(args))
		for _, a := range args {
			fn, fargs, key, label := unwindDepOf(a)
			if key == "" {
				return nil, fmt.Errorf("task.Deps: cannot use %T as a dependency", a)
			}
			h.edges = append(h.edges, unwindEdge{
				Parent:     parent,
				Dependency: label,
				Mode:       mode,
				Args:       unwindStrings(fargs),
			})
			invocations = append(invocations, invocation{fn: fn, args: fargs, key: key, label: label})
		}
		if h.unwind {
			return nil, errGraphUnwind
		}
		for _, inv := range invocations {
			if h.seen[inv.key] {
				continue
			}
			h.seen[inv.key] = true
			h.stack = append(h.stack, inv.label)
			res, err := v.Call(inv.fn, inv.args)
			h.stack = h.stack[:len(h.stack)-1]
			if err != nil {
				return nil, err
			}
			if err := unwindResultErr(res); err != nil {
				return nil, err
			}
		}
		return runtime.NIL, nil
	}
}

func unwindDepOf(a runtime.Value) (runtime.Value, []runtime.Value, string, string) {
	if n, ok := a.(*runtime.Named); ok {
		a = n.V
	}
	switch x := a.(type) {
	case *runtime.GoValue:
		if c, ok := x.V.(unwindTaskCall); ok {
			var key strings.Builder
			key.WriteString(fmt.Sprintf("%p", c.fn))
			for _, a := range c.args {
				s := unwindString(a)
				key.WriteString(fmt.Sprintf("|%d:%s", len(s), s))
			}
			return c.fn, c.args, key.String(), unwindDepLabel(c.fn)
		}
	case *runtime.Function:
		return x, nil, fmt.Sprintf("%p", x), x.Name
	case *runtime.Closure, *runtime.BoundMethod, *runtime.BuiltinFunc:
		return x, nil, fmt.Sprintf("%p", x), fmt.Sprintf("%T", x)
	}
	return nil, nil, "", ""
}

func unwindDepLabel(fn runtime.Value) string {
	if f, ok := fn.(*runtime.Function); ok {
		return f.Name
	}
	return fmt.Sprintf("%T", fn)
}

func unwindResultErr(v runtime.Value) error {
	switch x := v.(type) {
	case *runtime.GoValue:
		return runtime.ErrorOf(x)
	case *runtime.Tuple:
		if len(x.Elems) > 0 {
			return unwindResultErr(x.Elems[len(x.Elems)-1])
		}
	}
	return nil
}

func unwindStrings(args []runtime.Value) []string {
	out := make([]string, 0, len(args))
	for _, arg := range args {
		out = append(out, unwindString(arg))
	}
	return out
}

func unwindString(v runtime.Value) string {
	switch x := v.(type) {
	case nil:
		return ""
	case *runtime.Named:
		return unwindString(x.V)
	case string:
		return x
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	case *runtime.GoValue:
		if nested, ok := x.V.(runtime.Value); ok {
			return unwindString(nested)
		}
		return fmt.Sprint(x.V)
	case runtime.Nil, *runtime.TypedNil, *runtime.IfaceNil:
		return "<nil>"
	default:
		return fmt.Sprint(x)
	}
}

func unwindEdgeKey(edge unwindEdge) string {
	return edge.Parent + "->" + edge.Dependency + "(" + strings.Join(edge.Args, ",") + "):" + edge.Mode
}

func subtractUnwindEdges(normal, kept []unwindEdge) []unwindEdge {
	remaining := map[string]int{}
	for _, edge := range kept {
		remaining[unwindEdgeKey(edge)]++
	}
	var dropped []unwindEdge
	for _, edge := range normal {
		key := unwindEdgeKey(edge)
		if remaining[key] > 0 {
			remaining[key]--
			continue
		}
		dropped = append(dropped, edge)
	}
	return dropped
}
