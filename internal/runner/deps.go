package runner

import (
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/podhmo/minigo/runtime"
	"github.com/podhmo/zuru/internal/events"
)

// depState is one dependency's lifecycle: claimed once per zuru invocation,
// then either spawned (Deps) or run inline on the claimant's goroutine
// (SerialDeps). The wait edges let cyclic waits fail instead of deadlocking.
type depState struct {
	label  string
	key    string
	spanID string
	owner  *runtime.Task
	task   *runtime.Task
	done   chan struct{}
	err    error
}

func (st *depState) wait() error {
	if st.task != nil {
		err := st.task.Wait()
		if st.err != nil {
			return st.err
		}
		return err
	}
	<-st.done
	return st.err
}

func (st *depState) finished() bool {
	if st.task != nil {
		select {
		case <-st.task.Done:
			return true
		default:
			return false
		}
	}
	select {
	case <-st.done:
		return true
	default:
		return false
	}
}

func (st *depState) waiter() *runtime.Task {
	if st.task != nil {
		return st.task
	}
	return st.owner
}

func taskInAncestry(t, cur *runtime.Task) bool {
	for c := cur; c != nil; c = c.Parent {
		if c == t {
			return true
		}
	}
	return false
}

func (r *Runner) claimDep(key string, cur *runtime.Task, label string, spawn func(*depState) *runtime.Task) (*depState, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if st, ok := r.depStates[key]; ok {
		return st, false
	}
	st := &depState{label: label, key: key, owner: cur, done: make(chan struct{})}
	if spawn != nil {
		st.task = spawn(st)
	}
	r.depStates[key] = st
	return st, true
}

func (r *Runner) await(cur *runtime.Task, st *depState, label string) error {
	r.mu.Lock()
	if st.finished() {
		r.mu.Unlock()
		return st.wait()
	}
	r.waits[cur] = st
	labels := []string{st.label}
	cyclic := false
	for w := st.waiter(); w != nil; {
		if w == cur {
			cyclic = true
			break
		}
		nx, ok := r.waits[w]
		if !ok || nx.finished() {
			break
		}
		labels = append(labels, nx.label)
		w = nx.waiter()
	}
	if cyclic {
		delete(r.waits, cur)
		r.mu.Unlock()
		labels = append(labels, labels[0])
		return fmt.Errorf("%s: dependency cycle: %s", label, strings.Join(labels, " -> "))
	}
	r.mu.Unlock()
	defer r.unwait(cur)
	return st.wait()
}

func (r *Runner) unwait(cur *runtime.Task) {
	r.mu.Lock()
	delete(r.waits, cur)
	r.mu.Unlock()
}

func (r *Runner) deps(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
	cur := v.Task()
	parentSpan, parentTask := r.currentInvocation(v)
	states := make([]*depState, 0, len(args))
	for _, a := range args {
		fn, fargs, key, label := depOf(a)
		if key == "" {
			return nil, fmt.Errorf("task.Deps: cannot use %T as a dependency", a)
		}
		inv := invocation{spanID: r.emitter.NewSpanID(), task: label, parent: parentSpan, key: key}
		r.emitDepEdge(parentSpan, parentTask, label, key, "parallel", fargs)
		st, mine := r.claimDep(key, cur, label, func(st *depState) *runtime.Task {
			return v.Spawn(&runtime.BuiltinFunc{Name: "dep:" + label, Fn: func(depVM runtime.VMCaller, _ []runtime.Value) (runtime.Value, error) {
				if t := depVM.Task(); t != nil {
					r.setTaskInvocation(t, inv)
				}
				_, err := r.callDependency(depVM, inv, fn, fargs)
				// minigo treats an error returned by a spawned builtin as
				// process-fatal. zuru records dependency failure on depState
				// instead so sibling lifecycles can drain normally.
				st.err = err
				return runtime.NIL, nil
			}}, nil)
		})
		if mine {
			st.spanID = inv.spanID
		} else {
			r.emitTaskSkip(parentSpan, parentTask, label, key)
			if w := st.waiter(); w == cur || taskInAncestry(w, cur) {
				return nil, fmt.Errorf("task.Deps: dependency cycle at %s", label)
			}
		}
		states = append(states, st)
	}
	var firstErr error
	var firstLabel string
	for _, st := range states {
		if err := r.await(cur, st, "task.Deps"); err != nil && firstErr == nil {
			firstErr = err
			firstLabel = st.label
		}
	}
	if scope := r.currentExitScope(); scope != nil {
		if obs, ok := scope.request(); ok {
			matched := false
			for _, st := range states {
				if st.spanID != obs.spanID {
					continue
				}
				err := st.err
				var exitErr *exitError
				if err == nil || !errors.As(err, &exitErr) {
					err = newExitError(obs.code)
				}
				firstErr = err
				firstLabel = st.label
				matched = true
				break
			}
			if !matched {
				for _, st := range states {
					if _, ok := errors.AsType[*exitError](st.err); ok {
						firstErr = st.err
						firstLabel = st.label
						break
					}
				}
			}
		}
	}
	if firstErr != nil {
		return nil, &dependencyError{label: firstLabel, err: firstErr}
	}
	return runtime.NIL, nil
}

func (r *Runner) serialDeps(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
	cur := v.Task()
	parentSpan, parentTask := r.currentInvocation(v)
	for _, a := range args {
		fn, fargs, key, label := depOf(a)
		if key == "" {
			return nil, fmt.Errorf("task.SerialDeps: cannot use %T as a dependency", a)
		}
		inv := invocation{spanID: r.emitter.NewSpanID(), task: label, parent: parentSpan, key: key}
		r.emitDepEdge(parentSpan, parentTask, label, key, "serial", fargs)
		st, mine := r.claimDep(key, cur, label, nil)
		if !mine {
			r.emitTaskSkip(parentSpan, parentTask, label, key)
			if w := st.waiter(); w == cur || taskInAncestry(w, cur) {
				return nil, fmt.Errorf("task.SerialDeps: dependency cycle at %s", label)
			}
			if err := r.await(cur, st, "task.SerialDeps"); err != nil {
				return nil, &dependencyError{label: label, err: err}
			}
			continue
		}
		st.spanID = inv.spanID
		_, err := r.withInvocation(v, inv, func() (runtime.Value, error) {
			return r.callDependency(v, inv, fn, fargs)
		})
		st.err = err
		close(st.done)
		if err != nil {
			return nil, &dependencyError{label: label, err: err}
		}
	}
	return runtime.NIL, nil
}

func (r *Runner) callDependency(v runtime.VMCaller, inv invocation, fn runtime.Value, args []runtime.Value) (runtime.Value, error) {
	start := time.Now()
	r.mu.Lock()
	r.runCount++
	r.mu.Unlock()
	startData := map[string]any{
		"name":   inv.task,
		"args":   dependencyArgs(args),
		"origin": "dependency",
	}
	if inv.key != "" {
		startData["key"] = inv.key
	}
	r.emitter.EmitContext("task.start", inv.spanID, inv.parent, inv.task, startData)
	res, callErr := v.Call(fn, args)
	err := callErr
	if err == nil {
		err = resultErr(res)
	}
	if st := r.currentExitScope(); st != nil {
		if obs, ok := st.request(); ok && obs.spanID == inv.spanID {
			err = newExitError(obs.code)
		}
	}
	status := "ok"
	cancelled := isCancellation(r.ctx, err)
	if err != nil {
		status = "error"
	}
	if cancelled {
		status = "cancelled"
		if err == nil {
			err = r.ctx.Err()
		}
	}
	data := map[string]any{"status": status, "duration_ms": events.DurationMS(start)}
	if err != nil {
		maps.Copy(data, errorEventData(r.ctx, "task", inv.task, err))
	}
	r.emitter.EmitContext("task.end", inv.spanID, inv.parent, inv.task, data)
	return res, err
}

func dependencyArgs(args []runtime.Value) []any {
	return eventArgs(args)
}

func (r *Runner) emitDepEdge(parentSpan, parentTask, dep, key, mode string, args []runtime.Value) {
	r.emitter.EmitContext("dep.edge", "", parentSpan, parentTask, map[string]any{
		"parent_task":     parentTask,
		"dependency_task": dep,
		"mode":            mode,
		"key":             key,
		"args":            dependencyArgs(args),
	})
}

func (r *Runner) emitTaskSkip(parentSpan, parentTask, dep, key string) {
	r.emitter.EmitContext("task.skip", "", parentSpan, parentTask, map[string]any{
		"name":   dep,
		"key":    key,
		"reason": "dedup",
	})
}

func depOf(a runtime.Value) (runtime.Value, []runtime.Value, string, string) {
	if n, ok := a.(*runtime.Named); ok {
		a = n.V
	}
	switch x := a.(type) {
	case *runtime.GoValue:
		if c, ok := x.V.(taskCall); ok {
			var key strings.Builder
			key.WriteString(fmt.Sprintf("%p", c.fn))
			for _, a := range c.args {
				s := strOf(a)
				key.WriteString(fmt.Sprintf("|%d:%s", len(s), s))
			}
			return c.fn, c.args, key.String(), depLabel(c.fn)
		}
	case *runtime.Function:
		return x, nil, fmt.Sprintf("%p", x), x.Name
	case *runtime.Closure, *runtime.BoundMethod, *runtime.BuiltinFunc:
		return x, nil, fmt.Sprintf("%p", x), fmt.Sprintf("%T", x)
	}
	return nil, nil, "", ""
}

func depLabel(fn runtime.Value) string {
	if f, ok := fn.(*runtime.Function); ok {
		return f.Name
	}
	return fmt.Sprintf("%T", fn)
}
