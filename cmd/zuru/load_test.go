package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestModuleLessRunUsesTaskfileCwdAndVersionMetadata(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import (
    "os"
    "github.com/podhmo/zuru/task"
)

// Default writes relative.
func Default() error { return os.WriteFile("created.txt", []byte("x"), 0644) }
`,
	})
	if err := os.Remove(filepath.Join(dir, "go.mod")); err != nil {
		t.Fatal(err)
	}
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	if _, err := os.Stat(filepath.Join(dir, "created.txt")); err != nil {
		t.Fatalf("relative file was not created in Taskfile dir: %v", err)
	}
	start := eventsOfType(events, "run.start")[0]
	if start.Data["zuru"] == "" || start.Data["minigo"] == "" || start.Data["go"] == "" {
		t.Fatalf("version metadata missing: %#v", start.Data)
	}
}

func TestIndependentRunsDoNotShareSessionState(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

var n int

// Default increments state.
func Default() { n++; task.Log("n", n) }
`,
	})
	for i := range 2 {
		code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
		if code != 0 {
			t.Fatalf("run %d exit code = %d", i, code)
		}
		logs := eventsOfType(events, "log")
		if len(logs) != 1 || logs[0].Data["message"] != "n 1" {
			t.Fatalf("run %d did not start with fresh state: %#v", i, logs)
		}
	}
}

func TestListDoesNotExecutePackageInitButRunDoes(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

var _ = noise()

func noise() int { task.Log("init-noise"); return 0 }

// Default runs.
func Default() { task.Log("task") }
`,
	})
	code, events := runCLI(t, "list", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("list exit code = %d", code)
	}
	if got := len(eventsOfType(events, "log")); got != 0 {
		t.Fatalf("list executed package init: %#v", eventsOfType(events, "log"))
	}
	code, events = runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("run exit code = %d", code)
	}
	messages := []string{}
	for _, ev := range eventsOfType(events, "log") {
		messages = append(messages, ev.Data["message"].(string))
	}
	if strings.Join(messages, ",") != "init-noise,task" {
		t.Fatalf("run init/log messages = %#v", messages)
	}
}

func TestRunWithoutGoToolchain(t *testing.T) {
	const marker = "ZURU_TEST_RUN_WITHOUT_GO"
	if os.Getenv(marker) == "1" {
		taskfile := os.Getenv(marker + "_TASKFILE")
		outDir := os.Getenv(marker + "_OUT")
		runToFile := func(name string, args ...string) {
			t.Helper()
			f, err := os.Create(filepath.Join(outDir, name))
			if err != nil {
				t.Fatal(err)
			}
			code := runMain(context.Background(), append(args, "-f", taskfile), f)
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			if code != 0 {
				t.Fatalf("%s exit code = %d", name, code)
			}
		}
		runToFile("list.jsonl", "list")
		runToFile("run.jsonl", "run")
		return
	}

	dir := t.TempDir()
	taskfile := filepath.Join(dir, "Taskfile.go")
	src := `//go:build task

package main

import (
    "fmt"
    "os"
    "github.com/podhmo/zuru/task"
)

// Default writes output through host-bound packages.
func Default() error {
    fmt.Println("fmt-ok")
    if err := os.MkdirAll("out", 0755); err != nil { return err }
    if err := os.WriteFile("out/marker", []byte("ok"), 0644); err != nil { return err }
    task.Log("done")
    return nil
}
`
	if err := os.WriteFile(taskfile, []byte(src), 0644); err != nil {
		t.Fatal(err)
	}
	emptyBin := filepath.Join(dir, "bin")
	if err := os.Mkdir(emptyBin, 0755); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestRunWithoutGoToolchain$")
	cmd.Env = append(os.Environ(),
		marker+"=1",
		marker+"_TASKFILE="+taskfile,
		marker+"_OUT="+dir,
		"PATH="+emptyBin,
		"GOROOT="+filepath.Join(dir, "missing-goroot"),
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("helper process: %v\n%s", err, output)
	}
	if _, err := os.Stat(filepath.Join(dir, "out", "marker")); err != nil {
		t.Fatalf("host-bound os effect missing: %v", err)
	}
	for _, name := range []string{"list.jsonl", "run.jsonl"} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		events := decodeEvents(t, b)
		end := eventsOfType(events, "run.end")
		if len(end) != 1 || end[0].Data["status"] != "ok" {
			t.Fatalf("%s run.end mismatch: %#v", name, events)
		}
		for _, ev := range eventsOfType(events, "load.package") {
			if _, hasErr := ev.Data["error"]; hasErr {
				t.Fatalf("%s has speculative host-internal load error: %#v", name, ev.Data)
			}
		}
	}
}

func TestRunWithoutGoToolchainSourceOnlyImportFails(t *testing.T) {
	const marker = "ZURU_TEST_RUN_WITHOUT_GO_SOURCE_ONLY"
	if os.Getenv(marker) == "1" {
		taskfile := os.Getenv(marker + "_TASKFILE")
		outDir := os.Getenv(marker + "_OUT")
		f, err := os.Create(filepath.Join(outDir, "run.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		code := runMain(context.Background(), []string{"run", "-f", taskfile}, f)
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(outDir, "code"), []byte(fmt.Sprint(code)), 0644); err != nil {
			t.Fatal(err)
		}
		return
	}

	dir := t.TempDir()
	taskfile := filepath.Join(dir, "Taskfile.go")
	src := `//go:build task

package main

import (
    "io/fs"
    "github.com/podhmo/zuru/task"
)

// Default uses a source-only stdlib package.
func Default() error {
    task.Log("valid", fs.ValidPath("x/y"))
    return nil
}
`
	if err := os.WriteFile(taskfile, []byte(src), 0644); err != nil {
		t.Fatal(err)
	}
	emptyBin := filepath.Join(dir, "bin")
	if err := os.Mkdir(emptyBin, 0755); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestRunWithoutGoToolchainSourceOnlyImportFails$")
	cmd.Env = append(os.Environ(),
		marker+"=1",
		marker+"_TASKFILE="+taskfile,
		marker+"_OUT="+dir,
		"PATH="+emptyBin,
		"GOROOT="+filepath.Join(dir, "missing-goroot"),
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("helper process: %v\n%s", err, output)
	}
	codeBytes, err := os.ReadFile(filepath.Join(dir, "code"))
	if err != nil {
		t.Fatal(err)
	}
	if string(codeBytes) != "1" {
		t.Fatalf("source-only import exit code = %q, want 1", codeBytes)
	}
	b, err := os.ReadFile(filepath.Join(dir, "run.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	for _, want := range []string{"GOROOT could not be determined", "executable file not found"} {
		if !strings.Contains(text, want) {
			t.Fatalf("run output lacks %q:\n%s", want, text)
		}
	}
	events := decodeEvents(t, b)
	end := eventsOfType(events, "run.end")
	if len(end) != 1 || end[0].Data["status"] != "error" {
		t.Fatalf("run.end mismatch: %#v", events)
	}
}

func TestLoadTraceClassificationAndDeclaredClosure(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import (
    "fmt"
    "os"
    "fixture.test/zuru-cli/subpkg"
)

// Default uses host-bound and user-source imports.
func Default() {
    fmt.Println(subpkg.Value())
    _ = os.Getenv("ZURU_TEST")
}
`,
		"subpkg/sub.go": `package subpkg

import "fixture.test/zuru-cli/transitive"

func Value() string { return transitive.Value() }
`,
		"transitive/transitive.go": `package transitive

func Value() string { return "ok" }
`,
	})
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("exit code = %d: %#v", code, events)
	}
	entries := eventsOfType(events, "load.entry")
	if len(entries) != 1 {
		t.Fatalf("load.entry count = %d", len(entries))
	}
	closure, ok := entries[0].Data["declared_import_closure"].([]any)
	if !ok || len(closure) == 0 {
		t.Fatalf("declared closure missing: %#v", entries[0].Data)
	}
	closureByPath := map[string]string{}
	for _, item := range closure {
		obj := item.(map[string]any)
		closureByPath[obj["path"].(string)] = obj["resolution"].(string)
		if obj["best_effort"] != true {
			t.Fatalf("closure entry lacks best_effort: %#v", obj)
		}
	}
	for path, want := range map[string]string{
		"fmt":                              "host-bound",
		"os":                               "host-bound",
		"fixture.test/zuru-cli/subpkg":     "user-source",
		"fixture.test/zuru-cli/transitive": "user-source",
	} {
		if closureByPath[path] != want {
			t.Fatalf("closure %s = %q, want %q: %#v", path, closureByPath[path], want, closureByPath)
		}
	}
	origins := map[string]string{}
	for _, ev := range eventsOfType(events, "load.package") {
		if path, ok := ev.Data["requested_import_path"].(string); ok {
			origins[path] = ev.Data["origin"].(string)
		}
	}
	if origins["fixture.test/zuru-cli/subpkg"] != "user-source" || origins["fixture.test/zuru-cli/transitive"] != "user-source" {
		t.Fatalf("user source origins mismatch: %#v", origins)
	}
	if origins["io/fs"] != "host-internal" {
		t.Fatalf("io/fs origin = %q, want host-internal: %#v", origins["io/fs"], origins)
	}
}

func TestLoadTraceSharedDirectImportIsAmbiguous(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import (
    "io/fs"
    "os"
)

// Default directly uses a package also materialized through host internals.
func Default() {
    _ = fs.ValidPath("x")
    _ = os.Getenv("ZURU_TEST")
}
`,
	})
	code, events := runCLI(t, "run", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("exit code = %d: %#v", code, events)
	}
	found := ""
	for _, ev := range eventsOfType(events, "load.package") {
		if ev.Data["requested_import_path"] == "io/fs" {
			found = ev.Data["origin"].(string)
		}
	}
	if found != "ambiguous" {
		t.Fatalf("io/fs origin = %q, want ambiguous", found)
	}
}
