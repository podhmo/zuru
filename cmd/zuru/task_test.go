package main

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestTaskLogFormatsSlicesWithoutInternals(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

// Default logs slices.
func Default() {
    xs := []string{"x", "y"}
    task.Log("slice", xs)
    task.Log("ints", []int{1, 2})
    task.Log("nested", [][]string{{"a"}, {"b", "c"}})
}

// Many logs variadic strings.
func Many(tags ...string) { task.Log("variadic", tags) }
`,
	})
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "Default", "Many:x,y")
	if code != 0 {
		t.Fatalf("exit code = %d: %#v", code, events)
	}
	logs := eventsOfType(events, "log")
	if len(logs) != 4 {
		t.Fatalf("log count = %d: %#v", len(logs), logs)
	}
	want := []string{"slice [x y]", "ints [1 2]", "nested [[a] [b c]]", "variadic [x y]"}
	for i, ev := range logs {
		if ev.Data["message"] != want[i] {
			t.Fatalf("log %d message = %#v, want %q", i, ev.Data["message"], want[i])
		}
	}
}

func TestTaskLogRendersNilLikeGo(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

// Default logs nil values.
func Default() error { var err error; task.Log("nilerr", err); task.Log("nil", nil); return nil }
`,
	})
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	logs := eventsOfType(events, "log")
	if len(logs) != 2 || logs[0].Data["message"] != "nilerr <nil>" || logs[1].Data["message"] != "nil <nil>" {
		t.Fatalf("nil log rendering mismatch: %#v", logs)
	}
}

func TestTypedTaskArgs(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import (
    "strings"
    "github.com/podhmo/zuru/task"
)

// Deploy deploys with typed scalar args.
func Deploy(env string, replicas int, dry bool) { task.Log(env, replicas, dry) }

// Join joins variadic strings.
func Join(parts ...string) { task.Log(strings.Join(parts, ",")) }

// Names joins a string slice.
func Names(xs []string) { task.Log(strings.Join(xs, ",")) }
`,
	})
	t.Run("positional scalar conversion", func(t *testing.T) {
		code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "Deploy:prod,3,true")
		if code != 0 {
			t.Fatalf("exit code = %d: %#v", code, events)
		}
		logs := eventsOfType(events, "log")
		if len(logs) != 1 || logs[0].Data["message"] != "prod 3 true" {
			t.Fatalf("typed positional log mismatch: %#v", logs)
		}
	})
	t.Run("variadic positional", func(t *testing.T) {
		code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "Join:a,b,c")
		if code != 0 {
			t.Fatalf("exit code = %d: %#v", code, events)
		}
		logs := eventsOfType(events, "log")
		if len(logs) != 1 || logs[0].Data["message"] != "a,b,c" {
			t.Fatalf("variadic log mismatch: %#v", logs)
		}
	})
	t.Run("json args string slice", func(t *testing.T) {
		code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "--task-json", `{"name":"Names","args":[["a","b"]]}`)
		if code != 0 {
			t.Fatalf("exit code = %d: %#v", code, events)
		}
		logs := eventsOfType(events, "log")
		if len(logs) != 1 || logs[0].Data["message"] != "a,b" {
			t.Fatalf("slice log mismatch: %#v", logs)
		}
	})
	t.Run("json params", func(t *testing.T) {
		code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"), "--task-json", `{"name":"Deploy","params":{"dry":true,"replicas":2,"env":"prod"}}`)
		if code != 0 {
			t.Fatalf("exit code = %d: %#v", code, events)
		}
		logs := eventsOfType(events, "log")
		if len(logs) != 1 || logs[0].Data["message"] != "prod 2 true" {
			t.Fatalf("params log mismatch: %#v", logs)
		}
	})
}

func TestTaskStartArgsUseCanonicalTypedRepresentation(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

// Deploy deploys with typed scalar args.
func Deploy(env string, replicas int, dry bool) {}

// Join joins variadic strings.
func Join(parts ...string) {}

// Names accepts a string slice.
func Names(xs []string) {}
`,
	})
	for _, tc := range []struct {
		name string
		args []string
		want []any
	}{
		{name: "positional scalars", args: []string{"Deploy:prod,3,true"}, want: []any{"prod", float64(3), true}},
		{name: "json ordered scalars", args: []string{"--task-json", `{"name":"Deploy","args":["prod",3,true]}`}, want: []any{"prod", float64(3), true}},
		{name: "json named scalars", args: []string{"--task-json", `{"name":"Deploy","params":{"dry":true,"replicas":3,"env":"prod"}}`}, want: []any{"prod", float64(3), true}},
		{name: "positional variadic", args: []string{"Join:a,b"}, want: []any{"a", "b"}},
		{name: "json ordered variadic", args: []string{"--task-json", `{"name":"Join","args":["a","b"]}`}, want: []any{"a", "b"}},
		{name: "json named variadic", args: []string{"--task-json", `{"name":"Join","params":{"parts":["a","b"]}}`}, want: []any{"a", "b"}},
		{name: "json string slice", args: []string{"--task-json", `{"name":"Names","args":[["a","b"]]}`}, want: []any{[]any{"a", "b"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"run", "-f", filepath.Join(dir, "Taskfile.go")}, tc.args...)
			code, events := runCLI(t, args...)
			if code != 0 {
				t.Fatalf("exit code = %d: %#v", code, events)
			}
			starts := eventsOfType(events, "task.start")
			if len(starts) != 1 {
				t.Fatalf("task.start count = %d: %#v", len(starts), starts)
			}
			if got := starts[0].Data["args"]; !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("task.start args = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestTypedTaskArgUsageErrors(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

// Deploy deploys with typed scalar args.
func Deploy(env string, replicas int, dry bool) {}
`,
	})
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{name: "missing", args: []string{"--task-json", `{"name":"Deploy","params":{"env":"prod","replicas":1}}`}, want: "missing required parameter"},
		{name: "unknown", args: []string{"--task-json", `{"name":"Deploy","params":{"env":"prod","replicas":1,"dry":true,"extra":1}}`}, want: "no parameter"},
		{name: "duplicate", args: []string{"--task-json", `{"name":"Deploy","params":{"env":"prod","env":"eu","replicas":1,"dry":true}}`}, want: "duplicate param"},
		{name: "conversion", args: []string{"Deploy:prod,not-int,true"}, want: "cannot parse"},
		{name: "args and params", args: []string{"--task-json", `{"name":"Deploy","args":["prod",1,true],"params":{"env":"prod","replicas":1,"dry":true}}`}, want: "cannot be combined"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"run", "-f", filepath.Join(dir, "Taskfile.go")}, tc.args...)
			code, events := runCLI(t, args...)
			if code != 2 {
				t.Fatalf("exit code = %d, want 2: %#v", code, events)
			}
			errs := eventsOfType(events, "error")
			if len(errs) != 1 {
				t.Fatalf("error event count = %d: %#v", len(errs), events)
			}
			errObj := errs[0].Data["error"].(map[string]any)
			if errObj["kind"] != "usage" || !strings.Contains(errObj["message"].(string), tc.want) {
				t.Fatalf("usage error mismatch: %#v", errObj)
			}
		})
	}
}

func TestTaskOutputTrimsOneTrailingNewline(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

// Default logs captured output.
func Default() error {
    out, err := task.Output("printf", "a\n\n")
    if err != nil { return err }
    task.Log("len", len(out), int(out[len(out)-1]))
    return nil
}
`,
	})
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("exit code = %d: %#v", code, events)
	}
	logs := eventsOfType(events, "log")
	if len(logs) != 1 || logs[0].Data["message"] != "len 2 10" {
		t.Fatalf("output newline mismatch: %#v", logs)
	}
}
