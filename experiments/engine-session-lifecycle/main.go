package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/podhmo/minigo"
	"github.com/podhmo/minigo/runtime"
)

const (
	parallelImportPath = "zuru.test/parallel"
	stateImportPath    = "zuru.test/state"
)

type outcome struct {
	Scenario   string         `json:"scenario"`
	Operation  string         `json:"operation"`
	Results    []string       `json:"results,omitempty"`
	Error      string         `json:"error,omitempty"`
	Details    map[string]any `json:"details,omitempty"`
	Unexpected string         `json:"unexpected,omitempty"`
}

type callResult struct {
	value   string
	err     error
	timeout bool
}

func main() {
	results := []outcome{
		scenarioTopLevelOneSession(),
		scenarioSameEngineIndependentRuns(),
		scenarioSessionPerIndependentRun(),
		scenarioEnginePerIndependentRun(),
		scenarioStatefulBindingInheritedSessions(),
		scenarioStatefulBindingReboundSessions(),
		scenarioCrossSessionOwner(),
		scenarioParallelEngineCallsSameSession(),
		scenarioParallelSpawnedDeps(),
		scenarioParallelIndependentRunSessions(),
		scenarioCancellationTaskReuse(),
		scenarioCancellationParallelSpawn(),
		scenarioCancellationInitReuse(),
	}

	failed := false
	enc := json.NewEncoder(os.Stdout)
	for _, r := range results {
		if r.Unexpected != "" {
			failed = true
		}
		if err := enc.Encode(r); err != nil {
			fmt.Fprintf(os.Stderr, "encode result: %v\n", err)
			os.Exit(1)
		}
	}
	if failed {
		os.Exit(1)
	}
}

func scenarioTopLevelOneSession() outcome {
	dir := writeNormalFixture("top-level-one-session")
	base := newBaseEngine(dir, nil)
	s := base.NewSession()
	files := []string{filepath.Join(dir, "Taskfile.go")}
	r1 := invoke(s, files, "Bump")
	r2 := invoke(s, files, "Bump")
	o := outcome{
		Scenario:  "top-level-one-session",
		Operation: "two sequential top-level tasks on one session",
		Results:   []string{r1.value, r2.value},
		Error:     joinErrors(r1.err, r2.err),
	}
	expect(&o, r1.err == nil && r2.err == nil, "sequential top-level calls failed: "+o.Error)
	expect(&o, r1.value == "n=1,inits=1", "first top-level task state mismatch: "+r1.value)
	expect(&o, r2.value == "n=2,inits=1", "second top-level task did not share package state/init: "+r2.value)
	return o
}

func scenarioSameEngineIndependentRuns() outcome {
	dir := writeNormalFixture("same-engine-independent-runs")
	e := newBaseEngine(dir, nil)
	files := []string{filepath.Join(dir, "Taskfile.go")}
	r1 := invoke(e, files, "Bump")
	r2 := invoke(e, files, "Bump")
	o := outcome{
		Scenario:  "same-engine-independent-runs",
		Operation: "two independent runs on one engine/session state",
		Results:   []string{r1.value, r2.value},
		Error:     joinErrors(r1.err, r2.err),
	}
	expect(&o, r1.err == nil && r2.err == nil, "same-engine runs failed: "+o.Error)
	expect(&o, r1.value == "n=1,inits=1", "first same-engine run state mismatch: "+r1.value)
	expect(&o, r2.value == "n=2,inits=1", "second independent run did not observe retained package state: "+r2.value)
	return o
}

func scenarioSessionPerIndependentRun() outcome {
	dir := writeNormalFixture("session-per-independent-run")
	base := newBaseEngine(dir, nil)
	files := []string{filepath.Join(dir, "Taskfile.go")}
	r1 := invoke(base.NewSession(), files, "Bump")
	r2 := invoke(base.NewSession(), files, "Bump")
	o := outcome{
		Scenario:  "session-per-independent-run",
		Operation: "two independent runs, each on Engine.NewSession",
		Results:   []string{r1.value, r2.value},
		Error:     joinErrors(r1.err, r2.err),
	}
	expect(&o, r1.err == nil && r2.err == nil, "session-per-run calls failed: "+o.Error)
	expect(&o, r1.value == "n=1,inits=1", "first session state mismatch: "+r1.value)
	expect(&o, r2.value == "n=1,inits=1", "second session was not isolated: "+r2.value)
	return o
}

func scenarioEnginePerIndependentRun() outcome {
	dir := writeNormalFixture("engine-per-independent-run")
	cache := minigo.NewAssetCache()
	files := []string{filepath.Join(dir, "Taskfile.go")}
	r1 := invoke(newBaseEngine(dir, cache), files, "Bump")
	r2 := invoke(newBaseEngine(dir, cache), files, "Bump")
	o := outcome{
		Scenario:  "engine-per-independent-run",
		Operation: "two independent runs, each a new engine sharing AssetCache",
		Results:   []string{r1.value, r2.value},
		Error:     joinErrors(r1.err, r2.err),
	}
	expect(&o, r1.err == nil && r2.err == nil, "engine-per-run calls failed: "+o.Error)
	expect(&o, r1.value == "n=1,inits=1", "first engine state mismatch: "+r1.value)
	expect(&o, r2.value == "n=1,inits=1", "second engine was not isolated: "+r2.value)
	return o
}

func scenarioStatefulBindingInheritedSessions() outcome {
	dir := writeHostStateFixture("stateful-binding-inherited-sessions")
	base := newBaseEngine(dir, nil)
	files := []string{filepath.Join(dir, "Taskfile.go")}
	r1 := invoke(base.NewSession(), files, "HostState")
	r2 := invoke(base.NewSession(), files, "HostState")
	o := outcome{
		Scenario:  "stateful-binding-inherited-sessions",
		Operation: "two sessions inherit one stateful host binding from the base engine",
		Results:   []string{r1.value, r2.value},
		Error:     joinErrors(r1.err, r2.err),
	}
	expect(&o, r1.err == nil && r2.err == nil, "inherited stateful binding calls failed: "+o.Error)
	expect(&o, r1.value == "host=1", "first inherited stateful binding result mismatch: "+r1.value)
	expect(&o, r2.value == "host=2", "inherited stateful binding was not shared across sessions: "+r2.value)
	return o
}

func scenarioStatefulBindingReboundSessions() outcome {
	dir := writeHostStateFixture("stateful-binding-rebound-sessions")
	base := newBaseEngine(dir, nil)
	files := []string{filepath.Join(dir, "Taskfile.go")}
	s1 := base.NewSession()
	s1.Bind(stateImportPath, statefulBinds())
	s2 := base.NewSession()
	s2.Bind(stateImportPath, statefulBinds())
	r1 := invoke(s1, files, "HostState")
	r2 := invoke(s2, files, "HostState")
	o := outcome{
		Scenario:  "stateful-binding-rebound-sessions",
		Operation: "rebind run-scoped host state on each session before execution",
		Results:   []string{r1.value, r2.value},
		Error:     joinErrors(r1.err, r2.err),
	}
	expect(&o, r1.err == nil && r2.err == nil, "rebound stateful binding calls failed: "+o.Error)
	expect(&o, r1.value == "host=1", "first rebound stateful binding result mismatch: "+r1.value)
	expect(&o, r2.value == "host=1", "rebound stateful binding was not isolated: "+r2.value)
	return o
}

func scenarioCrossSessionOwner() outcome {
	dir := writeNormalFixture("cross-session-owner")
	base := newBaseEngine(dir, nil)
	s1 := base.NewSession()
	s2 := base.NewSession()
	file := filepath.Join(dir, "Taskfile.go")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	pkg, err := s1.Package(ctx, file)
	if err != nil {
		return outcome{Scenario: "cross-session-owner", Operation: "load package in session A", Error: err.Error(), Unexpected: "package load failed: " + err.Error()}
	}
	v1, err1 := s1.Call(ctx, pkg, "Bump")
	_, err2 := s2.Call(ctx, pkg, "Bump")
	o := outcome{
		Scenario:  "cross-session-owner",
		Operation: "call a package object owned by another session",
		Results:   []string{fmt.Sprint(v1)},
		Error:     joinErrors(err1, err2),
		Details: map[string]any{
			"same_session_error":  errorString(err1),
			"cross_session_error": errorString(err2),
		},
	}
	expect(&o, err1 == nil, "owner session could not call its package: "+errorString(err1))
	expect(&o, fmt.Sprint(v1) == "n=1,inits=1", "owner session result mismatch: "+fmt.Sprint(v1))
	expect(&o, err2 != nil && strings.Contains(err2.Error(), "different session"), "cross-session package call did not fail with owner error: "+errorString(err2))
	return o
}

func scenarioParallelEngineCallsSameSession() outcome {
	dir := writeNormalFixture("parallel-engine-calls-same-session")
	base := newBaseEngine(dir, nil)
	s := base.NewSession()
	file := filepath.Join(dir, "Taskfile.go")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	pkg, err := s.Package(ctx, file)
	if err != nil {
		return outcome{Scenario: "parallel-engine-calls-same-session", Operation: "load package", Error: err.Error(), Unexpected: "package load failed: " + err.Error()}
	}
	values := make([]string, 2)
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, err := s.Call(ctx, pkg, "BumpLoop")
			values[i] = fmt.Sprint(v)
			errs[i] = err
		}()
	}
	wg.Wait()
	final := invoke(s, []string{file}, "State")
	o := outcome{
		Scenario:  "parallel-engine-calls-same-session",
		Operation: "concurrent Engine.Call on one session/package",
		Results:   sortedCopy(values),
		Error:     joinErrors(errs...),
		Details: map[string]any{
			"final_state": final.value,
			"final_error": errorString(final.err),
		},
	}
	expect(&o, errs[0] == nil && errs[1] == nil, "parallel Engine.Call failed: "+o.Error)
	expect(&o, final.err == nil && final.value == "n=200,inits=1", "parallel Engine.Call final state mismatch: "+final.value+" err="+errorString(final.err))
	return o
}

func scenarioParallelSpawnedDeps() outcome {
	dir := writeNormalFixture("parallel-spawned-deps")
	base := newBaseEngine(dir, nil)
	s := base.NewSession()
	files := []string{filepath.Join(dir, "Taskfile.go")}
	r := invoke(s, files, "ParallelEntry")
	o := outcome{
		Scenario:  "parallel-spawned-deps",
		Operation: "dependency-style VMCaller.Spawn inside one script process",
		Results:   []string{r.value},
		Error:     errorString(r.err),
	}
	expect(&o, r.err == nil, "spawned dependency run failed: "+errorString(r.err))
	expect(&o, r.value == "n=200,inits=1", "spawned dependency state mismatch: "+r.value)
	return o
}

func scenarioParallelIndependentRunSessions() outcome {
	dir := writeNormalFixture("parallel-independent-run-sessions")
	base := newBaseEngine(dir, nil)
	files := []string{filepath.Join(dir, "Taskfile.go")}
	sessions := []*minigo.Engine{base.NewSession(), base.NewSession()}
	values := make([]string, len(sessions))
	errs := make([]error, len(sessions))
	var wg sync.WaitGroup
	for i, s := range sessions {
		wg.Add(1)
		go func(i int, s *minigo.Engine) {
			defer wg.Done()
			r := invoke(s, files, "BumpLoop")
			values[i] = r.value
			errs[i] = r.err
		}(i, s)
	}
	wg.Wait()
	o := outcome{
		Scenario:  "parallel-independent-run-sessions",
		Operation: "parallel independent runs on separate sessions",
		Results:   sortedCopy(values),
		Error:     joinErrors(errs...),
	}
	expect(&o, errs[0] == nil && errs[1] == nil, "parallel independent sessions failed: "+o.Error)
	expect(&o, sameStrings(values, []string{"n=100,inits=1", "n=100,inits=1"}), "separate sessions were not isolated: "+strings.Join(values, ","))
	return o
}

func scenarioCancellationTaskReuse() outcome {
	dir := writeNormalFixture("cancellation-task-reuse")
	base := newBaseEngine(dir, nil)
	s := base.NewSession()
	files := []string{filepath.Join(dir, "Taskfile.go")}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	cancelled := invokeAsync(ctx, s, files, "Cancelable", 2*time.Second)
	same := invoke(s, files, "Bump")
	fresh := invoke(base.NewSession(), files, "Bump")
	o := outcome{
		Scenario:  "cancellation-task-reuse",
		Operation: "cancel a task after a partial package-state mutation, then reuse same and fresh sessions",
		Results:   []string{same.value, fresh.value},
		Error:     errorString(cancelled.err),
		Details: map[string]any{
			"cancel_timeout": cancelled.timeout,
			"started":        exists(filepath.Join(dir, "cancel-started")),
			"finished":       exists(filepath.Join(dir, "cancel-finished")),
			"same_session":   same.value,
			"fresh_session":  fresh.value,
			"same_error":     errorString(same.err),
			"fresh_error":    errorString(fresh.err),
		},
	}
	expect(&o, cancelled.err != nil && !cancelled.timeout, "cancellable task did not finish promptly with an error")
	expect(&o, exists(filepath.Join(dir, "cancel-started")), "partial cancellation marker missing")
	expect(&o, !exists(filepath.Join(dir, "cancel-finished")), "cancelled task reached completion marker")
	expect(&o, same.err == nil && same.value == "n=2,inits=1", "same session after cancellation did not retain partial state as n=2: "+same.value+" err="+errorString(same.err))
	expect(&o, fresh.err == nil && fresh.value == "n=1,inits=1", "fresh session after cancellation was not isolated: "+fresh.value+" err="+errorString(fresh.err))
	return o
}

func scenarioCancellationParallelSpawn() outcome {
	dir := writeNormalFixture("cancellation-parallel-spawn")
	base := newBaseEngine(dir, nil)
	s := base.NewSession()
	files := []string{filepath.Join(dir, "Taskfile.go")}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(150*time.Millisecond, cancel)
	cancelled := invokeAsync(ctx, s, files, "ParallelSleep", 2*time.Second)
	o := outcome{
		Scenario:  "cancellation-parallel-spawn",
		Operation: "cancel dependency-style parallel spawned tasks in one script process",
		Error:     errorString(cancelled.err),
		Details: map[string]any{
			"cancel_timeout": cancelled.timeout,
			"a_started":      exists(filepath.Join(dir, "sleep-a-started")),
			"b_started":      exists(filepath.Join(dir, "sleep-b-started")),
			"a_finished":     exists(filepath.Join(dir, "sleep-a-finished")),
			"b_finished":     exists(filepath.Join(dir, "sleep-b-finished")),
		},
	}
	expect(&o, cancelled.err != nil && !cancelled.timeout, "parallel sleep did not finish promptly with an error")
	expect(&o, exists(filepath.Join(dir, "sleep-a-started")), "sleep A did not start")
	expect(&o, exists(filepath.Join(dir, "sleep-b-started")), "sleep B did not start")
	expect(&o, !exists(filepath.Join(dir, "sleep-a-finished")), "cancelled sleep A reached completion marker")
	expect(&o, !exists(filepath.Join(dir, "sleep-b-finished")), "cancelled sleep B reached completion marker")
	return o
}

func scenarioCancellationInitReuse() outcome {
	dir := writeSlowInitFixture("cancellation-init-reuse")
	base := newBaseEngine(dir, nil)
	s := base.NewSession()
	files := []string{filepath.Join(dir, "Taskfile.go")}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(80*time.Millisecond, cancel)
	cancelled := invokeAsync(ctx, s, files, "Bump", 2*time.Second)
	initStartedAfterCancel := exists(filepath.Join(dir, "init-started"))
	initFinishedAfterCancel := exists(filepath.Join(dir, "init-finished"))
	same := invokeAsync(context.Background(), s, files, "Bump", 700*time.Millisecond)
	fresh := invoke(base.NewSession(), files, "Bump")
	o := outcome{
		Scenario:  "cancellation-init-reuse",
		Operation: "cancel package initialization, then retry same and fresh sessions",
		Results:   []string{same.value, fresh.value},
		Error:     errorString(cancelled.err),
		Details: map[string]any{
			"cancel_timeout": cancelled.timeout,
			"init_started":   initStartedAfterCancel,
			"init_finished":  initFinishedAfterCancel,
			"same_result":    same.value,
			"same_error":     errorString(same.err),
			"same_timeout":   same.timeout,
			"fresh_result":   fresh.value,
			"fresh_error":    errorString(fresh.err),
		},
	}
	expect(&o, cancelled.err != nil && !cancelled.timeout, "slow init did not finish promptly with an error")
	expect(&o, initStartedAfterCancel, "init start marker missing")
	expect(&o, !initFinishedAfterCancel, "cancelled init reached completion marker")
	expect(&o, same.err != nil && !same.timeout, "same session retry after cancelled init did not fail loudly: result="+same.value+" err="+errorString(same.err))
	expect(&o, fresh.err == nil && fresh.value == "n=11,inits=1", "fresh session did not rerun initialization cleanly: "+fresh.value+" err="+errorString(fresh.err))
	return o
}

func parallelBinds() map[string]runtime.Value {
	return map[string]runtime.Value{
		"Run2": &runtime.BuiltinFunc{Name: "parallel.Run2", Fn: func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
			if len(args) != 2 {
				return nil, fmt.Errorf("parallel.Run2 needs 2 args, got %d", len(args))
			}
			tasks := make([]*runtime.Task, 0, len(args))
			for i, fn := range args {
				fn := fn
				label := fmt.Sprintf("parallel.dep%d", i)
				tasks = append(tasks, v.Spawn(&runtime.BuiltinFunc{Name: label, Fn: func(v runtime.VMCaller, _ []runtime.Value) (runtime.Value, error) {
					return v.Call(fn, nil)
				}}, nil))
			}
			for _, t := range tasks {
				if err := t.Wait(); err != nil {
					return nil, err
				}
			}
			return runtime.NIL, nil
		}},
	}
}

func statefulBinds() map[string]runtime.Value {
	count := 0
	return map[string]runtime.Value{
		"Bump": &runtime.BuiltinFunc{Name: "state.Bump", Fn: func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
			count++
			return fmt.Sprintf("host=%d", count), nil
		}},
	}
}

func newBaseEngine(dir string, cache *minigo.AssetCache) *minigo.Engine {
	opts := []minigo.Option{
		minigo.WithWorkingDir(dir),
		minigo.WithOutput(io.Discard),
	}
	if cache != nil {
		opts = append(opts, minigo.WithAssetCache(cache))
	}
	e := minigo.NewEngine(dir, opts...)
	e.Bind(parallelImportPath, parallelBinds())
	e.Bind(stateImportPath, statefulBinds())
	return e
}

func invoke(e *minigo.Engine, files []string, fn string) callResult {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	v, err := e.RunFiles(ctx, files, fn)
	return callResult{value: fmt.Sprint(v), err: err}
}

func invokeAsync(ctx context.Context, e *minigo.Engine, files []string, fn string, timeout time.Duration) callResult {
	type result struct {
		v   any
		err error
	}
	ch := make(chan result, 1)
	go func() {
		v, err := e.RunFiles(ctx, files, fn)
		ch <- result{v: v, err: err}
	}()
	select {
	case r := <-ch:
		return callResult{value: fmt.Sprint(r.v), err: r.err}
	case <-time.After(timeout):
		return callResult{timeout: true, err: fmt.Errorf("timed out after %s", timeout)}
	}
}

func writeNormalFixture(slug string) string {
	dir := tempDir(slug)
	writeFiles(dir, map[string]string{
		"go.mod": "module fixture.test/lifecycle\n\ngo 1.27.0\n",
		"Taskfile.go": `//go:build task

package main

import (
	"fmt"
	"os"
	"sync"
	"time"

	parallel "zuru.test/parallel"
)

var n int
var inits int
var mu sync.Mutex

func init() { inits++ }

func State() string { return fmt.Sprintf("n=%d,inits=%d", n, inits) }

func Bump() string {
	mu.Lock()
	defer mu.Unlock()
	n++
	return State()
}

func BumpLoop() string {
	for i := 0; i < 100; i++ {
		mu.Lock()
		n++
		mu.Unlock()
		time.Sleep(time.Millisecond)
	}
	return State()
}

func ParallelEntry() string {
	parallel.Run2(BumpLoop, BumpLoop)
	return State()
}

func ParallelSleep() {
	parallel.Run2(SleepA, SleepB)
}

func SleepA() {
	_ = os.WriteFile("sleep-a-started", []byte("yes\n"), 0644)
	time.Sleep(time.Second)
	_ = os.WriteFile("sleep-a-finished", []byte("yes\n"), 0644)
}

func SleepB() {
	_ = os.WriteFile("sleep-b-started", []byte("yes\n"), 0644)
	time.Sleep(time.Second)
	_ = os.WriteFile("sleep-b-finished", []byte("yes\n"), 0644)
}

func Cancelable() string {
	mu.Lock()
	n++
	mu.Unlock()
	_ = os.WriteFile("cancel-started", []byte("yes\n"), 0644)
	time.Sleep(time.Second)
	mu.Lock()
	n += 10
	mu.Unlock()
	_ = os.WriteFile("cancel-finished", []byte("yes\n"), 0644)
	return State()
}
`,
	})
	return dir
}

func writeHostStateFixture(slug string) string {
	dir := tempDir(slug)
	writeFiles(dir, map[string]string{
		"go.mod": "module fixture.test/hoststate\n\ngo 1.27.0\n",
		"Taskfile.go": `//go:build task

package main

import state "zuru.test/state"

func HostState() string { return state.Bump() }
`,
	})
	return dir
}

func writeSlowInitFixture(slug string) string {
	dir := tempDir(slug)
	writeFiles(dir, map[string]string{
		"go.mod": "module fixture.test/lifecycleinit\n\ngo 1.27.0\n",
		"Taskfile.go": `//go:build task

package main

import (
	"fmt"
	"os"
	"time"
)

var n int
var inits int

func init() {
	inits++
	_ = os.WriteFile("init-started", []byte("yes\n"), 0644)
	time.Sleep(300 * time.Millisecond)
	n += 10
	_ = os.WriteFile("init-finished", []byte("yes\n"), 0644)
}

func State() string { return fmt.Sprintf("n=%d,inits=%d", n, inits) }

func Bump() string {
	n++
	return State()
}
`,
	})
	return dir
}

func tempDir(slug string) string {
	dir, err := os.MkdirTemp("", "zuru-engine-session-"+slug+"-")
	must(err)
	return dir
}

func writeFiles(dir string, files map[string]string) {
	for name, src := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		must(os.MkdirAll(filepath.Dir(path), 0755))
		must(os.WriteFile(path, []byte(src), 0644))
	}
}

func sortedCopy(xs []string) []string {
	ys := append([]string(nil), xs...)
	sort.Strings(ys)
	return ys
}

func sameStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	g := sortedCopy(got)
	w := sortedCopy(want)
	for i := range g {
		if g[i] != w[i] {
			return false
		}
	}
	return true
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func expect(o *outcome, ok bool, message string) {
	if !ok && o.Unexpected == "" {
		o.Unexpected = message
	}
}

func joinErrors(errs ...error) string {
	parts := make([]string, 0, len(errs))
	for _, err := range errs {
		if err != nil {
			parts = append(parts, err.Error())
		}
	}
	return strings.Join(parts, " | ")
}

func errorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}
