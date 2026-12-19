package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/podhmo/minigo"
	"github.com/podhmo/minigo/runtime"
)

type outcome struct {
	Scenario       string `json:"scenario"`
	OK             bool   `json:"ok"`
	Value          string `json:"value,omitempty"`
	ValueType      string `json:"value_type,omitempty"`
	Output         string `json:"output,omitempty"`
	Err            string `json:"error,omitempty"`
	ErrType        string `json:"error_type,omitempty"`
	TrapCode       string `json:"trap_code,omitempty"`
	IsPanic        bool   `json:"is_panic,omitempty"`
	IsExitRequest  bool   `json:"is_exit_request,omitempty"`
	IsContextCause bool   `json:"is_context_cause,omitempty"`
	ResultError    string `json:"result_error,omitempty"`
	Unexpected     string `json:"unexpected,omitempty"`
}

func main() {
	results := []outcome{
		scenarioArgsString(),
		scenarioArgsArity(),
		scenarioArgsInt(),
		scenarioArgsBool(),
		scenarioArgsSlice(),
		scenarioArgsVariadic(),
		scenarioErrorReturn(),
		scenarioPanic(),
		scenarioUnsupportedTrap(),
		scenarioUndefinedTrap(),
		scenarioParseError(),
		scenarioDuplicateSymbol(),
		scenarioCancellation(),
	}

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

func scenarioArgsString() outcome {
	dir, file := fixture(`package main
import "fmt"
func Pair(a, b string) { fmt.Println(a + "|" + b) }
`)
	r := invoke(dir, file, "Pair", "left", "right")
	o := classify("args-strings", r)
	expect(&o, r.err == nil && r.output == "left|right\n", "string args did not reach the script: "+oneLine(r.err))
	return o
}

func scenarioArgsArity() outcome {
	dir, file := fixture(`package main
func Pair(a, b string) {}
`)
	few := invoke(dir, file, "Pair", "only-one")
	o := classify("args-arity-too-few", few)
	expect(&o, few.err != nil && strings.Contains(few.err.Error(), "not enough arguments"), "too-few-args error shape changed: "+oneLine(few.err))

	many := invoke(dir, file, "Pair", "a", "b", "c")
	m := classify("args-arity-too-many", many)
	// The outer result records the too-few case. Fold the too-many probe into
	// the same scenario output so the report has both raw shapes without
	// pretending that minigo has one combined error.
	o.Output = strings.TrimSpace(o.Output + "\ntoo-many:" + oneLine(many.err))
	expect(&o, many.err != nil && strings.Contains(many.err.Error(), "too many arguments"), "too-many-args error shape changed: "+oneLine(many.err))
	_ = m
	return o
}

func scenarioArgsInt() outcome {
	dir, file := fixture(`package main
import "fmt"
func TakesInt(n int) { fmt.Println("int", n) }
`)
	fromString := invoke(dir, file, "TakesInt", "1")
	o := classify("args-int-from-cli-string", fromString)
	expect(&o, fromString.err != nil, "string was silently accepted as int")

	fromInt := invoke(dir, file, "TakesInt", minigo.ValueOf(1))
	o.Output = strings.TrimSpace(o.Output + "\nfrom-int output:" + fromInt.output + " error:" + oneLine(fromInt.err))
	expect(&o, fromInt.err == nil && fromInt.output == "int 1\n", "int64 host value did not satisfy int param")
	return o
}

func scenarioArgsBool() outcome {
	dir, file := fixture(`package main
import "fmt"
func TakesBool(v bool) { fmt.Println("bool", v) }
`)
	fromString := invoke(dir, file, "TakesBool", "true")
	o := classify("args-bool-from-cli-string", fromString)
	expect(&o, fromString.err != nil, "string was silently accepted as bool")

	fromBool := invoke(dir, file, "TakesBool", minigo.ValueOf(true))
	o.Output = strings.TrimSpace(o.Output + "\nfrom-bool output:" + fromBool.output + " error:" + oneLine(fromBool.err))
	expect(&o, fromBool.err == nil && fromBool.output == "bool true\n", "bool host value did not satisfy bool param")
	return o
}

func scenarioArgsSlice() outcome {
	dir, file := fixture(`package main
import "fmt"
func TakesSlice(xs []string) { fmt.Println("slice", len(xs), xs[0]) }
`)
	r := invoke(dir, file, "TakesSlice", minigo.ValueOf([]string{"a", "b"}))
	o := classify("args-string-slice-from-host", r)
	expect(&o, r.err != nil || r.output != "", "slice probe produced neither output nor error")
	o.Output = strings.TrimSpace(o.Output + "\nprobe output:" + r.output + " error:" + oneLine(r.err))
	return o
}

func scenarioArgsVariadic() outcome {
	dir, file := fixture(`package main
import "fmt"
import "strings"
func Join(xs ...string) { fmt.Println(strings.Join(xs, ",")) }
`)
	r := invoke(dir, file, "Join", "a", "b")
	o := classify("args-variadic-strings", r)
	expect(&o, r.err != nil || r.output != "", "variadic probe produced neither output nor error")
	o.Output = strings.TrimSpace(o.Output + "\nprobe output:" + r.output + " error:" + oneLine(r.err))
	return o
}

func scenarioErrorReturn() outcome {
	dir, file := fixture(`package main
import "fmt"
func Fail() error { return fmt.Errorf("task failed intentionally") }
`)
	r := invoke(dir, file, "Fail")
	o := classify("task-error-return", r)
	o.ResultError = errorString(resultErr(r.value))
	expect(&o, r.err == nil, "returned error was treated as an engine failure: "+oneLine(r.err))
	expect(&o, o.ResultError == "task failed intentionally", "returned error was not preserved in the result value")
	return o
}

func scenarioPanic() outcome {
	dir, file := fixture(`package main
func Boom() { panic("boom") }
`)
	r := invoke(dir, file, "Boom")
	o := classify("script-panic", r)
	expect(&o, r.err != nil && o.IsPanic, "script panic was not exposed as *runtime.Panic")
	return o
}

func scenarioUnsupportedTrap() outcome {
	dir, file := fixture(`package main
var state any
func Unsupported() { _ = state + ":" }
`)
	r := invoke(dir, file, "Unsupported")
	o := classify("runtime-trap-unsupported-type-operation", r)
	expect(&o, r.err != nil && o.TrapCode == string(runtime.TrapCodeUnsupported), "unsupported type operation was not an MG-UNSUPPORTED trap")
	return o
}

func scenarioUndefinedTrap() outcome {
	dir, file := fixture(`package main
func Task() { helper() }
`)
	r := invoke(dir, file, "Task")
	o := classify("runtime-trap-undefined", r)
	expect(&o, r.err != nil && o.TrapCode == string(runtime.TrapCodeUndefined), "undefined helper was not an MG-UNDEF trap")
	return o
}

func scenarioParseError() outcome {
	dir, file := fixture(`package main
func Task( {
`)
	r := invoke(dir, file, "Task")
	o := classify("load-parse-error", r)
	expect(&o, r.err != nil && o.TrapCode == "" && !o.IsPanic, "parse error was classified as a runtime script error")
	expect(&o, strings.Contains(r.err.Error(), "expected"), "parse error did not retain parser detail: "+oneLine(r.err))
	return o
}

func scenarioDuplicateSymbol() outcome {
	dir, file := fixture(`package main
func Task() {}
func Task() {}
`)
	r := invoke(dir, file, "Task")
	o := classify("load-index-duplicate-symbol", r)
	expect(&o, r.err != nil && o.TrapCode == "" && !o.IsPanic, "duplicate symbol was classified as a runtime script error")
	expect(&o, strings.Contains(r.err.Error(), "redeclared"), "duplicate symbol error lost compiler detail: "+oneLine(r.err))
	return o
}

func scenarioCancellation() outcome {
	dir, file := fixture(`package main
import "time"
func Task() { time.Sleep(5 * time.Second) }
`)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	r := invokeWithContext(ctx, dir, file, "Task")
	o := classify("cancellation-context", r)
	expect(&o, r.err != nil, "cancelled script returned success")
	expect(&o, strings.Contains(r.err.Error(), "process exited"), "cancellation error shape changed: "+oneLine(r.err))
	o.Output = "errors.Is(context.Canceled)=" + fmt.Sprint(errors.Is(r.err, context.Canceled))
	return o
}

type invocation struct {
	value  runtime.Value
	err    error
	output string
}

func invoke(dir, file, name string, args ...runtime.Value) invocation {
	return invokeWithContext(context.Background(), dir, file, name, args...)
}

func invokeWithContext(ctx context.Context, dir, file, name string, args ...runtime.Value) invocation {
	var out bytes.Buffer
	e := minigo.NewEngine(dir, minigo.WithWorkingDir(dir), minigo.WithOutput(&out))
	v, err := e.RunFiles(ctx, []string{file}, name, args...)
	return invocation{value: v, err: err, output: out.String()}
}

func classify(scenario string, r invocation) outcome {
	o := outcome{
		Scenario: scenario,
		OK:       r.err == nil,
		Value:    fmt.Sprint(r.value),
		Output:   r.output,
		Err:      firstLines(errorString(r.err), 3),
	}
	if r.value != nil {
		o.ValueType = fmt.Sprintf("%T", r.value)
	}
	if r.err != nil {
		o.ErrType = fmt.Sprintf("%T", r.err)
		var trap *runtime.Trap
		if errors.As(r.err, &trap) {
			o.TrapCode = string(trap.StableCode())
		}
		var p *runtime.Panic
		o.IsPanic = errors.As(r.err, &p)
		var exitReq *runtime.ExitRequest
		o.IsExitRequest = errors.As(r.err, &exitReq)
		o.IsContextCause = errors.Is(r.err, context.Canceled)
	}
	return o
}

func resultErr(v runtime.Value) error {
	switch x := v.(type) {
	case *runtime.GoValue:
		return runtime.ErrorOf(x)
	case *runtime.Tuple:
		if len(x.Elems) > 0 {
			return resultErr(x.Elems[len(x.Elems)-1])
		}
	}
	return nil
}

func fixture(src string) (dir, file string) {
	dir, err := os.MkdirTemp("", "zuru-task-invocation-errors-")
	if err != nil {
		panic(err)
	}
	file = filepath.Join(dir, "Taskfile.go")
	must(os.WriteFile(file, []byte(src), 0644))
	must(os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module fixture\n\ngo 1.27.0\n"), 0644))
	return dir, file
}

func expect(o *outcome, ok bool, message string) {
	if !ok && o.Unexpected == "" {
		o.Unexpected = message
	}
}

func errorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func oneLine(err error) string {
	return strings.ReplaceAll(errorString(err), "\n", " | ")
}

func firstLines(s string, n int) string {
	if s == "" {
		return ""
	}
	lines := strings.Split(s, "\n")
	if len(lines) <= n {
		return s
	}
	return strings.Join(lines[:n], "\n") + "..."
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}
