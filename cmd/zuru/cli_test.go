package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitCreatesTaskfileAndRefusesOverwrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "Taskfile.go")
	code, events := runCLI(t, "init", "-f", path)
	if code != 0 {
		t.Fatalf("init exit code = %d: %#v", code, events)
	}
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"//go:build task", "func Default() error", "task.Deps(Lint, Build)", "task.F(Compile", "func Deploy(env string, replicas int, dryRun bool) error"} {
		if !strings.Contains(string(src), want) {
			t.Fatalf("generated Taskfile lacks %q:\n%s", want, src)
		}
	}
	results := eventsOfType(events, "init.result")
	if len(results) != 1 || results[0].Data["status"] != "created" {
		t.Fatalf("init events mismatch: %#v", results)
	}

	code, events = runCLI(t, "run", "-f", path)
	if code != 0 {
		t.Fatalf("generated Taskfile run exit code = %d: %#v", code, events)
	}

	code, events = runCLI(t, "init", "-f", path)
	if code != 2 {
		t.Fatalf("overwrite exit code = %d, want 2", code)
	}
	errs := eventsOfType(events, "error")
	if len(errs) != 1 || errs[0].Data["error"].(map[string]any)["kind"] != "usage" {
		t.Fatalf("overwrite error mismatch: %#v", errs)
	}
}

func TestDoctorWithoutGoCommandDegradesToolingChecks(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

// Default runs the task.
func Default() error { return nil }
`,
	})
	path := filepath.Join(dir, "Taskfile.go")
	t.Setenv("PATH", t.TempDir())

	code, events := runCLI(t, "doctor", "-f", path)
	if code != 0 {
		t.Fatalf("doctor exit code = %d: %#v", code, events)
	}
	checks := eventsOfType(events, "doctor.check")
	byName := map[string]testEvent{}
	for _, ev := range checks {
		byName[ev.Data["check"].(string)] = ev
	}
	if byName["go_toolchain"].Data["status"] != "warn" {
		t.Fatalf("go_toolchain check mismatch: %#v", checks)
	}
	if got := byName["named_file_smoke"].Data["message"]; got != "go test named-file smoke check skipped" {
		t.Fatalf("named_file_smoke message mismatch: %#v", checks)
	}
	if byName["runtime_source_inputs"].Data["status"] != "ok" {
		t.Fatalf("runtime_source_inputs should be ok for host-bound-only imports: %#v", checks)
	}
	hint := byName["runtime_source_inputs"].Data["hint"].(string)
	if !strings.Contains(hint, "commands run by the task may still require Go") {
		t.Fatalf("host-bound runtime hint overclaims Go-less execution: %#v", byName["runtime_source_inputs"].Data)
	}
}

func TestDoctorTreatsInternalHostBindingsAsRuntimeHostBound(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import (
	"internal/godebug"

	"github.com/podhmo/zuru/task"
)

// Default uses an internal host-bound package.
func Default() error {
	task.Log("setting", godebug.New("x").Name())
	return nil
}
`,
	})
	t.Setenv("PATH", t.TempDir())

	code, events := runCLI(t, "doctor", "-f", filepath.Join(dir, "Taskfile.go"))
	if code != 0 {
		t.Fatalf("doctor exit code = %d: %#v", code, events)
	}
	for _, ev := range eventsOfType(events, "doctor.check") {
		if ev.Data["check"] == "runtime_source_inputs" && ev.Data["status"] != "ok" {
			t.Fatalf("runtime_source_inputs mismatch: %#v", ev.Data)
		}
	}
}

func TestDoctorScansRuntimeImportsAcrossFileSet(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

// Default runs helper work.
func Default() error {
	task.Log("root")
	return Helper()
}
`,
		"Helper.go": `//go:build task

package main

import "io/fs"

// Helper uses a source-only stdlib package.
func Helper() error {
	_ = fs.ValidPath("x")
	return nil
}
`,
	})
	t.Setenv("PATH", t.TempDir())

	code, events := runCLI(t, "doctor", "-f", filepath.Join(dir, "Taskfile.go"), "-f", filepath.Join(dir, "Helper.go"))
	if code != 0 {
		t.Fatalf("doctor exit code = %d: %#v", code, events)
	}
	checks := eventsOfType(events, "doctor.check")
	byName := map[string]testEvent{}
	for _, ev := range checks {
		byName[ev.Data["check"].(string)] = ev
	}
	runtimeInputs := byName["runtime_source_inputs"].Data
	if runtimeInputs["status"] != "warn" || !strings.Contains(runtimeInputs["message"].(string), "io/fs") {
		t.Fatalf("runtime_source_inputs should include helper file imports: %#v", runtimeInputs)
	}
}

func TestDoctorExplainsRuntimeSourceInputsWithoutGo(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"Taskfile.go": `//go:build task

package main

import (
	"io/fs"

	"example.com/worker"
	"github.com/podhmo/zuru/task"
)

// Default uses source inputs.
func Default() error {
	task.Log(fs.ValidPath("x"))
	return worker.Build()
}
`,
	})
	path := filepath.Join(dir, "Taskfile.go")
	t.Setenv("PATH", t.TempDir())

	code, events := runCLI(t, "doctor", "-f", path)
	if code != 0 {
		t.Fatalf("doctor exit code = %d: %#v", code, events)
	}
	checks := eventsOfType(events, "doctor.check")
	byName := map[string]testEvent{}
	for _, ev := range checks {
		byName[ev.Data["check"].(string)] = ev
	}
	runtimeInputs := byName["runtime_source_inputs"].Data
	if runtimeInputs["status"] != "warn" {
		t.Fatalf("runtime_source_inputs status mismatch: %#v", checks)
	}
	message := runtimeInputs["message"].(string)
	for _, want := range []string{"io/fs", "example.com/worker"} {
		if !strings.Contains(message, want) {
			t.Fatalf("runtime_source_inputs message lacks %q: %#v", want, runtimeInputs)
		}
	}
	hint := runtimeInputs["hint"].(string)
	for _, want := range []string{"readable GOROOT", "does not download modules"} {
		if !strings.Contains(hint, want) {
			t.Fatalf("runtime_source_inputs hint lacks %q: %#v", want, runtimeInputs)
		}
	}
}

func TestDoctorReportsToolingGuidance(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "Taskfile.go")
	code, _ := runCLI(t, "init", "-f", path)
	if code != 0 {
		t.Fatalf("init exit code = %d", code)
	}
	code, events := runCLI(t, "doctor", "-f", path)
	if code != 0 {
		t.Fatalf("doctor exit code = %d: %#v", code, events)
	}
	checks := eventsOfType(events, "doctor.check")
	byName := map[string]testEvent{}
	for _, ev := range checks {
		byName[ev.Data["check"].(string)] = ev
	}
	if byName["taskfile"].Data["status"] != "ok" || byName["build_tag"].Data["status"] != "ok" {
		t.Fatalf("taskfile checks mismatch: %#v", checks)
	}
	if byName["module"].Data["status"] != "warn" || byName["zuru_dependency"].Data["status"] != "warn" {
		t.Fatalf("module guidance mismatch: %#v", checks)
	}
	if _, ok := byName["named_file_smoke"]; !ok {
		t.Fatalf("named file smoke check missing: %#v", checks)
	}
}

func TestShortHelpPointsToLongHelp(t *testing.T) {
	code, output := runCLIOutput(t, "help")
	if code != 0 {
		t.Fatalf("help exit code = %d", code)
	}
	if !strings.Contains(output, "use zuru help --long") {
		t.Fatalf("short help lacks long-help guidance:\n%s", output)
	}
	for _, omitted := range []string{"Execution model:", "Taskfile API quick reference:", "Version provenance:", "zuru --help", "zuru -h", "zuru --version"} {
		if strings.Contains(output, omitted) {
			t.Fatalf("short help contains unexpected text %q:\n%s", omitted, output)
		}
	}
}

func TestLongHelpDocumentsTraceAndCompositionContracts(t *testing.T) {
	code, output := runCLIOutput(t, "help", "--long")
	if code != 0 {
		t.Fatalf("help exit code = %d", code)
	}
	text := output
	if strings.HasPrefix(text, "{") || strings.Contains(text, `"type":"help"`) {
		t.Fatalf("help should be plain text, got:\n%s", text)
	}
	if strings.Contains(text, `as JSON\n  zuru list`) {
		t.Fatalf("help contains a literal newline escape:\n%s", text)
	}
	for _, want := range []string{
		"stdin and explicit env are stored only as digests",
		"non-rewindable streaming stdin is a strict replay error",
		"replayed commands are not executed; filesystem and other external side effects are not reproduced",
		"--rerun-failed is not replay: it executes the current Taskfile again, so side effects can recur",
		"dry-run returns empty task.Output output, so output-dependent branches can differ from real runs",
		"zuru run -f subdir/Taskfile.go",
		"nested event forwarding into the parent event stream is not guaranteed",
		"GOFLAGS=-tags=task",
		"go doc github.com/podhmo/zuru/task",
		"source-only standard-library imports need a readable GOROOT",
		"external module source needs local source or an existing module cache",
		"task.Output(name string, args ...string) (string, error); empty output in dry-run",
		"editor and go doc support need the module dependency",
		"zuru init creates a representative starter Taskfile",
		"the working directory is the Taskfile directory",
		"--quiet (-q) suppresses routine stdout events",
		"quiet and text-format run output are projections of the same full JSONL event stream",
		"run.end with run_record_path",
		"run_record_incomplete",
		"zuru run stores that stream in .zuru/runs/<run_id>.jsonl",
		"run records persist after successful runs and may contain command/script output verbatim",
		"zuru show reads a stored run record and writes selected original events",
		"with --task or --failed, show output is limited to matching spans",
		"zuru list is static discovery; zuru run is the execution check",
		"Taskfiles are trusted code",
		"[]string parameters require --task-json",
		"explicitly named files load even when build tags would exclude them",
		"zuru_revision, zuru_revision_time, and zuru_revision_dirty",
		"--format text or ZURU_REPORT_FORMAT=text",
		"Help output is always plain text",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("help lacks %q:\n%s", want, text)
		}
	}
}

func TestConventionalHelpAndVersionFlags(t *testing.T) {
	for _, arg := range []string{"--help", "-h"} {
		code, output := runCLIOutput(t, arg)
		if code != 0 {
			t.Fatalf("%s exit code = %d", arg, code)
		}
		if !strings.Contains(output, "Usage:") || strings.HasPrefix(output, "{") {
			t.Fatalf("%s should print plain help, got %q", arg, output)
		}
	}

	code, events := runCLI(t, "--version")
	if code != 0 {
		t.Fatalf("--version exit code = %d", code)
	}
	versions := eventsOfType(events, "version")
	if len(versions) != 1 || versions[0].Data["zuru"] == "" {
		t.Fatalf("version event mismatch: %#v", events)
	}
}

func TestRunHelpAliasPrintsPlainHelp(t *testing.T) {
	for _, arg := range []string{"--help", "-h"} {
		code, output := runCLIOutput(t, "run", arg)
		if code != 0 {
			t.Fatalf("run %s exit code = %d", arg, code)
		}
		if !strings.Contains(output, "Usage:") || strings.HasPrefix(output, "{") {
			t.Fatalf("run %s should print plain help, got %q", arg, output)
		}
	}
}

func TestNoArgsUsageErrorPointsToHelp(t *testing.T) {
	code, events := runCLI(t)
	if code != 2 {
		t.Fatalf("no-args exit code = %d, want 2", code)
	}
	errs := eventsOfType(events, "error")
	if len(errs) != 1 {
		t.Fatalf("error events = %#v", errs)
	}
	errObj := errs[0].Data["error"].(map[string]any)
	if errObj["kind"] != "usage" || !strings.Contains(errObj["message"].(string), "zuru help") {
		t.Fatalf("no-args error mismatch: %#v", errObj)
	}
}

func TestResolveZuruVersion(t *testing.T) {
	for _, tc := range []struct {
		name          string
		stamped       string
		moduleVersion string
		want          string
	}{
		{name: "stamped release", stamped: "v0.2.0", moduleVersion: "v0.0.0-20261220000000-abcdefabcdef", want: "v0.2.0"},
		{name: "module install", stamped: "dev", moduleVersion: "v0.0.0-20261220000000-abcdefabcdef", want: "v0.0.0-20261220000000-abcdefabcdef"},
		{name: "local build", stamped: "dev", moduleVersion: "(devel)", want: "dev"},
		{name: "no build info", stamped: "dev", moduleVersion: "", want: "dev"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveZuruVersion(tc.stamped, tc.moduleVersion); got != tc.want {
				t.Fatalf("resolveZuruVersion() = %q, want %q", got, tc.want)
			}
		})
	}
}
