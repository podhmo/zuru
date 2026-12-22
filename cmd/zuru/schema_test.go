package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	zuruevents "github.com/podhmo/zuru/internal/events"
	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"
)

func validateEventsAgainstSchema(t *testing.T, output []byte) {
	t.Helper()
	compiler := jsonschema.NewCompiler()
	compiler.AssertFormat()
	id := zuruevents.SchemaDocument()["$id"].(string)
	if err := compiler.AddResource(id, zuruevents.SchemaDocument()); err != nil {
		t.Fatal(err)
	}
	schema, err := compiler.Compile(id)
	if err != nil {
		t.Fatal(err)
	}
	for line := range bytes.SplitSeq(bytes.TrimSpace(output), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		value, err := jsonschema.UnmarshalJSON(bytes.NewReader(line))
		if err != nil {
			t.Fatalf("decode event: %v: %s", err, line)
		}
		if err := schema.Validate(value); err != nil {
			t.Fatalf("event does not match schema: %v\nevent: %s", err, line)
		}
	}
}

func runCLIValidatingSchema(t *testing.T, args ...string) (int, []testEvent) {
	t.Helper()
	var buf bytes.Buffer
	code := runMain(context.Background(), args, &buf)
	validateEventsAgainstSchema(t, buf.Bytes())
	return code, decodeEvents(t, buf.Bytes())
}

func TestEventSchemaValidatesSuccessfulRunEvents(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import (
    "fmt"
    "os"
    "github.com/podhmo/zuru/task"
)

// Prepare writes a file.
func Prepare() error {
    return os.WriteFile("prepared.txt", []byte("ok"), 0644)
}

// Deploy has typed arguments.
func Deploy(env string, replicas int, dryRun bool, tags []string, names ...string) error {
    task.Deps(Prepare)
    if err := task.Sh("printf schema-out; printf schema-err >&2"); err != nil { return err }
    task.Log("deploying", env)
    fmt.Println("script stdout")
    return nil
}
`,
	})
	code, events := runCLIValidatingSchema(t, "run", "--trace-effects", "-f", filepath.Join(dir, "Taskfile.go"), "--task-json", `{"name":"Deploy","params":{"env":"prod","replicas":2,"dryRun":true,"tags":["a"],"names":["x"]}}`)
	if code != 0 {
		t.Fatalf("exit code = %d: %#v", code, events)
	}
	for _, typ := range []string{"run.start", "load.entry", "load.package", "task.start", "dep.edge", "effect.start", "effect.end", "cmd.start", "cmd.stdout", "cmd.stderr", "cmd.end", "script.output", "log", "task.end", "run.end"} {
		if len(eventsOfType(events, typ)) == 0 {
			t.Fatalf("schema validation fixture did not emit %s", typ)
		}
	}
}

func TestEventSchemaValidatesDryRunEvents(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import (
    "os"
    "github.com/podhmo/zuru/task"
)

// Prepare writes a file.
func Prepare() error { return os.WriteFile("prepared.txt", nil, 0644) }

// Default runs commands.
func Default() error {
    task.Deps(Prepare)
    return task.Sh("printf never-run")
}
`,
	})
	code, events := runCLIValidatingSchema(t, "run", "--dry-run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("dry-run exit code = %d: %#v", code, events)
	}
	if len(eventsOfType(events, "task.skip"))+len(eventsOfType(events, "task.start")) == 0 {
		t.Fatalf("dry-run fixture lacks task lifecycle events")
	}
}

func TestEventSchemaValidatesDiscoveryAndFailureEvents(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "errors"

func Default() error { return nil }

// Deploy has typed arguments.
func Deploy(env string, replicas int, dryRun bool) error { return errors.New("boom") }

// Build has blank typed arguments.
func Build(_ string, _ int) {}

// Probe has one blank typed argument.
func Probe(_ string) {}
`,
	})
	file := filepath.Join(dir, "Taskfile.go")
	code, events := runCLIValidatingSchema(t, "list", "-f", file)
	if code != 0 {
		t.Fatalf("list exit code = %d: %#v", code, events)
	}
	infos := eventsOfType(events, "task.info")
	if len(infos) != 4 {
		t.Fatalf("task.info count = %d", len(infos))
	}
	var deploy, build testEvent
	for _, info := range infos {
		if info.Data["name"] == "Deploy" {
			deploy = info
		}
		if info.Data["name"] == "Build" {
			build = info
		}
		if info.Data["name"] == "Default" {
			if doc, hasDoc := info.Data["doc"]; !hasDoc || doc != "" {
				t.Fatalf("zero-arg task.info doc mismatch: %#v", info.Data)
			}
			if file, hasFile := info.Data["file"]; !hasFile || file != "Taskfile.go" {
				t.Fatalf("zero-arg task.info file mismatch: %#v", info.Data)
			}
		}
	}
	if deploy.Data == nil {
		t.Fatalf("Deploy task.info missing: %#v", infos)
	}
	paramsSchema, ok := deploy.Data["params_schema"].(map[string]any)
	if !ok || paramsSchema["additionalProperties"] != false {
		t.Fatalf("params_schema mismatch: %#v", deploy.Data)
	}
	properties := paramsSchema["properties"].(map[string]any)
	if properties["env"].(map[string]any)["type"] != "string" || properties["replicas"].(map[string]any)["type"] != "integer" || properties["dryRun"].(map[string]any)["type"] != "boolean" {
		t.Fatalf("params_schema properties mismatch: %#v", properties)
	}
	required := paramsSchema["required"].([]any)
	if len(required) != 3 || required[0] != "env" || required[1] != "replicas" || required[2] != "dryRun" {
		t.Fatalf("params_schema required mismatch: %#v", required)
	}

	if build.Data == nil {
		t.Fatalf("Build task.info missing: %#v", infos)
	}
	buildParamsSchema, ok := build.Data["params_schema"].(map[string]any)
	if !ok {
		t.Fatalf("Build params_schema mismatch: %#v", build.Data)
	}
	buildRequired := buildParamsSchema["required"].([]any)
	if len(buildRequired) != 2 || buildRequired[0] != "arg1" || buildRequired[1] != "arg2" {
		t.Fatalf("Build params_schema required mismatch: %#v", buildRequired)
	}
	paramCompiler := jsonschema.NewCompiler()
	if err := paramCompiler.AddResource("urn:build-params", buildParamsSchema); err != nil {
		t.Fatal(err)
	}
	buildSchema, err := paramCompiler.Compile("urn:build-params")
	if err != nil {
		t.Fatalf("Build params_schema does not compile: %v", err)
	}
	if err := buildSchema.Validate(map[string]any{"arg1": "x", "arg2": 2}); err != nil {
		t.Fatalf("Build params_schema rejects generated named input: %v", err)
	}

	code, events = runCLIValidatingSchema(t, "run", "-f", file, "--task-json", `{"name":"Build","params":{"arg1":"x","arg2":2}}`)
	if code != 0 {
		t.Fatalf("generated named blank-parameter input exit code = %d: %#v", code, events)
	}

	code, events = runCLIValidatingSchema(t, "run", "-f", file, "--task-json", `{"name":"Probe","params":{"_":"x"}}`)
	if code != 0 {
		t.Fatalf("single blank parameter input exit code = %d: %#v", code, events)
	}

	code, events = runCLIValidatingSchema(t, "run", "-f", file, "Deploy:prod,2,true")
	if code != 1 {
		t.Fatalf("failing run exit code = %d: %#v", code, events)
	}
	for _, typ := range []string{"task.end", "run.end"} {
		if len(eventsOfType(events, typ)) == 0 {
			t.Fatalf("failing fixture did not emit %s", typ)
		}
	}
}

func TestEventSchemaValidatesUtilityCommandEvents(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "Taskfile.go")
	for _, args := range [][]string{
		{"version"},
		{"init", "-f", file},
		{"doctor", "-f", file},
	} {
		code, _ := runCLIValidatingSchema(t, args...)
		if code != 0 {
			t.Fatalf("%s exit code = %d", strings.Join(args, " "), code)
		}
	}
}

func TestEventSchemaValidatesUsageErrorEvents(t *testing.T) {
	for _, args := range [][]string{{}, {"no-such-command"}} {
		code, events := runCLIValidatingSchema(t, args...)
		if code != 2 {
			t.Fatalf("%v exit code = %d, want 2", args, code)
		}
		if len(eventsOfType(events, "error")) == 0 {
			t.Fatalf("%v did not emit error event", args)
		}
	}
}

func TestHelpEventsPrintsCompilableSchema(t *testing.T) {
	code, output := runCLIOutput(t, "help", "events")
	if code != 0 {
		t.Fatalf("help events exit code = %d", code)
	}
	var document map[string]any
	if err := json.Unmarshal([]byte(output), &document); err != nil {
		t.Fatalf("schema is not JSON: %v", err)
	}
	compiler := jsonschema.NewCompiler()
	id := document["$id"].(string)
	if err := compiler.AddResource(id, document); err != nil {
		t.Fatal(err)
	}
	if _, err := compiler.Compile(id); err != nil {
		t.Fatal(err)
	}
	defs := document["$defs"].(map[string]any)
	for _, typ := range []string{"run.start", "run.end", "task.info", "cmd.end", "effect.end"} {
		if _, ok := defs[typ]; !ok {
			t.Fatalf("schema lacks event definition %s", typ)
		}
	}
}
