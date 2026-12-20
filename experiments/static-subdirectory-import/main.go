package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type commandResult struct {
	Command string `json:"command"`
	Code    int    `json:"code"`
	Output  string `json:"output,omitempty"`
}

type result struct {
	Scenario string          `json:"scenario"`
	Passed   bool            `json:"passed"`
	Detail   string          `json:"detail,omitempty"`
	Commands []commandResult `json:"commands,omitempty"`
	Facts    map[string]any  `json:"facts,omitempty"`
}

type event struct {
	Type string         `json:"type"`
	Task string         `json:"task"`
	Data map[string]any `json:"data"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	repo, err := filepath.Abs("../..")
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "zuru-static-subdirectory-import-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	stockBin := filepath.Join(tmp, "zuru-stock")
	if out, err := buildZuru(repo, stockBin); err != nil {
		return fmt.Errorf("build stock zuru: %w\n%s", err, out)
	}
	taggedBin, err := buildTaggedZuruSpike(repo, tmp)
	if err != nil {
		return err
	}

	fixture := filepath.Join(tmp, "fixture")
	writeSameModuleFixture(fixture, repo)
	brokenFixture := filepath.Join(tmp, "broken-fixture")
	writeSameModuleFixture(brokenFixture, repo)
	appendFile(filepath.Join(brokenFixture, "Taskfile.go"), "\n// Broken intentionally calls Build with the wrong shape.\nfunc Broken() error { return worker.Build(1) }\n")
	mainFixture := filepath.Join(tmp, "main-fixture")
	writePackageMainFixture(mainFixture)
	nestedFixture := filepath.Join(tmp, "nested-fixture")
	writeNestedModuleFixture(nestedFixture, repo)
	brokenImportFixture := filepath.Join(tmp, "broken-import-fixture")
	writeBrokenUnusedImportFixture(brokenImportFixture, repo)

	results := []result{
		scenarioGoTooling(fixture, brokenFixture),
		scenarioPackageMainImport(mainFixture),
		scenarioStockZuru(stockBin, fixture),
		scenarioTaggedZuruSpike(taggedBin, fixture),
		scenarioUnusedImportMaterialization(taggedBin, brokenImportFixture),
		scenarioNestedModule(stockBin, taggedBin, nestedFixture),
	}

	failed := false
	enc := json.NewEncoder(os.Stdout)
	for _, r := range results {
		if !r.Passed {
			failed = true
		}
		if err := enc.Encode(r); err != nil {
			return err
		}
	}
	if failed {
		return fmt.Errorf("one or more scenarios failed")
	}
	return nil
}

func scenarioGoTooling(fixture, brokenFixture string) result {
	r := result{Scenario: "go-tooling-with-task-tag", Passed: true}
	var failures []string
	add := func(cmd commandResult, code int, contains, message string) {
		r.Commands = append(r.Commands, cmd)
		if cmd.Code != code || (contains != "" && !strings.Contains(cmd.Output, contains)) {
			failures = append(failures, fmt.Sprintf("%s: code=%d output=%q", message, cmd.Code, cmd.Output))
		}
	}

	add(runGo(fixture, nil, "test", "./..."), 0, "", "default wildcard go test failed")
	add(runGo(fixture, nil, "test", "./worker"), 1, "build constraints exclude all Go files", "explicit untagged worker test did not show the build-constraint failure")
	taggedTest := runGo(fixture, nil, "test", "-tags", "task", "./...")
	add(taggedTest, 0, "fixture.test/static/worker", "tagged wildcard go test failed or omitted worker")
	add(runGo(fixture, nil, "test", "-tags", "task", "./worker"), 0, "", "explicit tagged worker go test failed")
	add(runGo(fixture, nil, "vet", "-tags", "task", "./..."), 0, "", "tagged go vet failed")
	add(runGo(fixture, nil, "build", "-tags", "task", "./..."), 0, "", "tagged go build failed")
	add(runGo(fixture, nil, "list", "-tags", "task", "-f", "{{ .GoFiles }}", "./worker"), 0, "[Taskfile.go]", "tagged go list did not select worker/Taskfile.go")
	add(runGo(fixture, []string{"GOFLAGS=-tags=task"}, "doc", "fixture.test/static/worker"), 1, "build constraints exclude all Go files", "go doc unexpectedly handled a package consisting only of tagged files")

	gopls, err := exec.LookPath("gopls")
	facts := map[string]any{}
	if err != nil {
		facts["gopls"] = "not installed; diagnostics scenarios skipped"
	} else {
		correct := runCommand(fixture, []string{"GOFLAGS=-tags=task"}, gopls, "check", "Taskfile.go", "worker/Taskfile.go")
		r.Commands = append(r.Commands, correct)
		if correct.Output != "" {
			failures = append(failures, "tagged gopls check of the correct static import fixture emitted diagnostics: "+correct.Output)
		}
		broken := runCommand(brokenFixture, []string{"GOFLAGS=-tags=task"}, gopls, "check", "Taskfile.go")
		r.Commands = append(r.Commands, broken)
		if !strings.Contains(broken.Output, "too many arguments in call to worker.Build") {
			failures = append(failures, "tagged gopls did not type-check across the static worker import: "+broken.Output)
		}
		def := runCommand(brokenFixture, nil, gopls, "check", "Taskfile.go")
		r.Commands = append(r.Commands, def)
		if strings.Contains(def.Output, "too many arguments in call to worker.Build") {
			failures = append(failures, "default gopls unexpectedly type-checked the tagged root Taskfile")
		}
		facts["gopls_static_typecheck"] = "GOFLAGS=-tags=task reports cross-package call type errors; default does not"
	}
	facts["wildcard_without_tags"] = "go test ./... succeeds because ./... skips the directory whose files are all excluded"
	facts["explicit_without_tags"] = "go test ./worker fails with build constraints exclude all Go files"
	facts["go_doc"] = "GOFLAGS=-tags=task does not make go doc read a package consisting only of tagged files"
	r.Facts = facts
	if len(failures) > 0 {
		r.Passed = false
		r.Detail = strings.Join(failures, "; ")
	}
	return r
}

func scenarioPackageMainImport(fixture string) result {
	r := result{Scenario: "package-main-is-not-importable", Passed: true}
	cmd := runGo(fixture, nil, "test", "-tags", "task", "./...")
	r.Commands = append(r.Commands, cmd)
	if cmd.Code != 1 || !strings.Contains(cmd.Output, "is a program, not an importable package") {
		r.Passed = false
		r.Detail = fmt.Sprintf("package main worker import did not fail as expected: code=%d output=%q", cmd.Code, cmd.Output)
	}
	r.Facts = map[string]any{
		"implication": "a statically imported subdirectory task package must not use package main",
	}
	return r
}

func scenarioStockZuru(bin, fixture string) result {
	r := result{Scenario: "stock-zuru-static-import", Passed: true}
	var failures []string

	listCmd, listRaw := runCommandFull(fixture, nil, bin, "list", "-f", "Taskfile.go")
	r.Commands = append(r.Commands, listCmd)
	names := taskInfoNames(parseEvents(listRaw))
	if listCmd.Code != 0 || !containsString(names, "Default") || containsString(names, "Build") {
		failures = append(failures, fmt.Sprintf("zuru list names=%v code=%d", names, listCmd.Code))
	}

	workerCmd, workerRaw := runCommandFull(fixture, nil, bin, "run", "-f", "worker/Taskfile.go", "Build")
	r.Commands = append(r.Commands, workerCmd)
	workerOut := commandStdoutText(parseEvents(workerRaw))
	if workerCmd.Code != 0 || !containsString(workerOut, filepath.Join(fixture, "worker")) {
		failures = append(failures, fmt.Sprintf("direct non-main worker run failed or cwd was not worker: code=%d stdout=%v", workerCmd.Code, workerOut))
	}

	runCmd, runRaw := runCommandFull(fixture, nil, bin, "run", "-f", "Taskfile.go", "Default")
	r.Commands = append(r.Commands, runCmd)
	if runCmd.Code != 1 || !strings.Contains(runRaw, "excluded by build constraints") {
		failures = append(failures, fmt.Sprintf("stock zuru static import did not fail with build constraints: code=%d", runCmd.Code))
	}

	r.Facts = map[string]any{
		"list":                    "static discovery succeeds and lists only entry-file tasks; imported worker Build is not a root task",
		"direct_worker":           "zuru can execute a non-main package Taskfile directly and anchors cwd at worker",
		"static_import_execution": "stock zuru cannot resolve the imported task-tag-only package because its resolver has no task build tag",
	}
	if len(failures) > 0 {
		r.Passed = false
		r.Detail = strings.Join(failures, "; ")
	}
	return r
}

func scenarioTaggedZuruSpike(bin, fixture string) result {
	r := result{Scenario: "tagged-zuru-static-import-spike", Passed: true}
	var failures []string
	facts := map[string]any{}

	removeMarkers(fixture)
	defCmd, defRaw := runCommandFull(fixture, nil, bin, "run", "-f", "Taskfile.go", "Default")
	r.Commands = append(r.Commands, defCmd)
	defEvents := parseEvents(defRaw)
	defStdout := commandStdoutText(defEvents)
	depEdges := countEvents(defEvents, "dep.edge", "Build")
	skips := countEvents(defEvents, "task.skip", "Build")
	depStarts := countDependencyStarts(defEvents, "Build")
	rootMarker := fileExists(filepath.Join(fixture, "worker-init.txt"))
	workerMarker := fileExists(filepath.Join(fixture, "worker", "worker-init.txt"))
	if defCmd.Code != 0 || depEdges != 2 || skips != 1 || depStarts != 1 || !containsString(defStdout, fixture) || containsString(defStdout, filepath.Join(fixture, "worker")) || !rootMarker || workerMarker {
		failures = append(failures, fmt.Sprintf("Default: code=%d depEdges=%d skips=%d depStarts=%d stdout=%v rootMarker=%v workerMarker=%v", defCmd.Code, depEdges, skips, depStarts, defStdout, rootMarker, workerMarker))
	}
	facts["deps_imported_function"] = "task.Deps(worker.Build, worker.Build) emits two dep.edge events, one dedup skip, and one Build dependency task"

	removeMarkers(fixture)
	directCmd, directRaw := runCommandFull(fixture, nil, bin, "run", "-f", "Taskfile.go", "DirectCall")
	r.Commands = append(r.Commands, directCmd)
	directEvents := parseEvents(directRaw)
	directStdout := commandStdoutText(directEvents)
	directDepEdges := countEvents(directEvents, "dep.edge", "Build")
	directStarted := runEndTaskStartedCount(directEvents)
	rootMarker = fileExists(filepath.Join(fixture, "worker-init.txt"))
	workerMarker = fileExists(filepath.Join(fixture, "worker", "worker-init.txt"))
	if directCmd.Code != 0 || directDepEdges != 0 || directStarted != float64(1) || !containsString(directStdout, fixture) || containsString(directStdout, filepath.Join(fixture, "worker")) || !rootMarker || workerMarker {
		failures = append(failures, fmt.Sprintf("DirectCall: code=%d depEdges=%d started=%v stdout=%v rootMarker=%v workerMarker=%v", directCmd.Code, directDepEdges, directStarted, directStdout, rootMarker, workerMarker))
	}
	facts["direct_call"] = "calling worker.Build() inline has no dependency metadata and is attributed to DirectCall"

	removeMarkers(fixture)
	otherCmd, otherRaw := runCommandFull(fixture, nil, bin, "run", "-f", "Taskfile.go", "Other")
	r.Commands = append(r.Commands, otherCmd)
	otherEvents := parseEvents(otherRaw)
	workerLoaded := hasPackageLoad(otherEvents, "fixture.test/static/worker")
	rootMarker = fileExists(filepath.Join(fixture, "worker-init.txt"))
	workerMarker = fileExists(filepath.Join(fixture, "worker", "worker-init.txt"))
	if otherCmd.Code != 0 || !workerLoaded || rootMarker || workerMarker {
		failures = append(failures, fmt.Sprintf("Other: code=%d workerLoaded=%v rootMarker=%v workerMarker=%v", otherCmd.Code, workerLoaded, rootMarker, workerMarker))
	}
	facts["unused_import"] = "the worker package is indexed/loaded even for Other, but its init side effect does not run until a member is used"
	facts["cwd"] = "in-process static delegation runs commands in the root Taskfile directory, unlike direct zuru -f worker/Taskfile.go execution"
	r.Facts = facts
	if len(failures) > 0 {
		r.Passed = false
		r.Detail = strings.Join(failures, "; ")
	}
	return r
}

func scenarioUnusedImportMaterialization(bin, fixture string) result {
	r := result{Scenario: "unused-import-materialization-probe", Passed: true}
	cmd, raw := runCommandFull(fixture, nil, bin, "run", "-f", "Taskfile.go", "Other")
	r.Commands = append(r.Commands, cmd)
	if cmd.Code != 1 || !strings.Contains(raw, "fixture.test/unusedprobe/worker") || !strings.Contains(raw, "expected ')'") {
		r.Passed = false
		r.Detail = fmt.Sprintf("unused-function import did not materialize the broken worker package: code=%d", cmd.Code)
	}
	r.Facts = map[string]any{
		"implication": "an import used only by an unexecuted function can still make another task fail at run time; initialization remains separate from package materialization",
	}
	return r
}

func scenarioNestedModule(stockBin, taggedBin, fixture string) result {
	r := result{Scenario: "nested-module-static-import", Passed: true}
	var failures []string

	goRoot := runGo(fixture, nil, "test", "-tags", "task", "./...")
	r.Commands = append(r.Commands, goRoot)
	if goRoot.Code != 0 {
		failures = append(failures, "tagged go test in root module failed: "+goRoot.Output)
	}
	goWorker := runGo(filepath.Join(fixture, "worker"), nil, "test", "-tags", "task", "./...")
	r.Commands = append(r.Commands, goWorker)
	if goWorker.Code != 0 {
		failures = append(failures, "tagged go test in nested worker module failed: "+goWorker.Output)
	}

	stockCmd, stockRaw := runCommandFull(fixture, nil, stockBin, "run", "-f", "Taskfile.go", "Default")
	r.Commands = append(r.Commands, stockCmd)
	if stockCmd.Code != 1 || !strings.Contains(stockRaw, "excluded by build constraints") {
		failures = append(failures, fmt.Sprintf("stock nested-module import did not fail with build constraints: code=%d", stockCmd.Code))
	}

	taggedCmd, taggedRaw := runCommandFull(fixture, nil, taggedBin, "run", "-f", "Taskfile.go", "Default")
	r.Commands = append(r.Commands, taggedCmd)
	events := parseEvents(taggedRaw)
	stdout := commandStdoutText(events)
	if taggedCmd.Code != 0 || countDependencyStarts(events, "Build") != 1 || !containsString(stdout, fixture) || containsString(stdout, filepath.Join(fixture, "worker")) {
		failures = append(failures, fmt.Sprintf("tagged nested-module import did not delegate in-process with root cwd: code=%d stdout=%v", taggedCmd.Code, stdout))
	}
	r.Facts = map[string]any{
		"go_tooling": "root -tags task type-checks the nested module dependency; ./... does not independently enumerate the nested module",
		"zuru_spike": "the tagged-resolver spike can import across require/replace module boundaries, but execution remains in the root engine and root cwd",
	}
	if len(failures) > 0 {
		r.Passed = false
		r.Detail = strings.Join(failures, "; ")
	}
	return r
}

func writeSameModuleFixture(root, repo string) {
	write(root, "go.mod", "module fixture.test/static\n\ngo 1.27.0\n\nrequire github.com/podhmo/zuru v0.0.0\n\nreplace github.com/podhmo/zuru => "+repo+"\n")
	write(root, "app.go", `package main

func main() {}
`)
	write(root, "Taskfile.go", `//go:build task

package main

import (
	"fixture.test/static/worker"
	"github.com/podhmo/zuru/task"
)

// Default delegates through a statically imported function.
func Default() error {
	task.Deps(worker.Build, worker.Build)
	return nil
}

// DirectCall invokes the imported function inline.
func DirectCall() error { return worker.Build() }

// Other does not use the statically imported worker member.
func Other() error {
	task.Log("other")
	return nil
}
`)
	write(root, "worker/Taskfile.go", `//go:build task

package worker

import (
	"os"

	"github.com/podhmo/zuru/task"
)

func init() {
	_ = os.WriteFile("worker-init.txt", []byte("init"), 0644)
}

// Build reports its working directory.
func Build() error {
	task.Log("worker build")
	return task.Run("pwd")
}
`)
}

func writeBrokenUnusedImportFixture(root, repo string) {
	write(root, "go.mod", "module fixture.test/unusedprobe\n\ngo 1.27.0\n\nrequire github.com/podhmo/zuru v0.0.0\n\nreplace github.com/podhmo/zuru => "+repo+"\n")
	write(root, "app.go", `package main

func main() {}
`)
	write(root, "Taskfile.go", `//go:build task

package main

import (
	"fixture.test/unusedprobe/worker"
	"github.com/podhmo/zuru/task"
)

// Other does not use worker in its execution path.
func Other() error {
	task.Log("other")
	return nil
}

func unused() string { return worker.Value() }
`)
	write(root, "worker/Taskfile.go", `//go:build task

package worker

import "os"

func Broken(
`)
}

func writePackageMainFixture(root string) {
	write(root, "go.mod", "module fixture.test/mainimport\n\ngo 1.27.0\n")
	write(root, "app.go", `package main

func main() {}
`)
	write(root, "Taskfile.go", `//go:build task

package main

import _ "fixture.test/mainimport/worker"

// Default imports the worker package only for compilation.
func Default() {}
`)
	write(root, "worker/Taskfile.go", `//go:build task

package main

// Build is a task-shaped function in package main.
func Build() {}
`)
}

func writeNestedModuleFixture(root, repo string) {
	write(root, "go.mod", "module fixture.test/rootmod\n\ngo 1.27.0\n\nrequire (\n\tgithub.com/podhmo/zuru v0.0.0\n\tfixture.test/workermod v0.0.0\n)\n\nreplace github.com/podhmo/zuru => "+repo+"\n\nreplace fixture.test/workermod => ./worker\n")
	write(root, "app.go", `package main

func main() {}
`)
	write(root, "Taskfile.go", `//go:build task

package main

import (
	worker "fixture.test/workermod"
	"github.com/podhmo/zuru/task"
)

// Default delegates into a nested module package.
func Default() error {
	task.Deps(worker.Build)
	return nil
}
`)
	write(root, "worker/go.mod", "module fixture.test/workermod\n\ngo 1.27.0\n\nrequire github.com/podhmo/zuru v0.0.0\n\nreplace github.com/podhmo/zuru => "+repo+"\n")
	write(root, "worker/Taskfile.go", `//go:build task

package worker

import "github.com/podhmo/zuru/task"

// Build reports its working directory.
func Build() error { return task.Run("pwd") }
`)
}

func buildZuru(repo, out string) ([]byte, error) {
	cmd := exec.Command("go", "build", "-o", out, "./cmd/zuru")
	cmd.Dir = repo
	return cmd.CombinedOutput()
}

func buildTaggedZuruSpike(repo, tmp string) (string, error) {
	copyRoot := filepath.Join(tmp, "zuru-tagged-spike")
	if err := os.MkdirAll(copyRoot, 0755); err != nil {
		return "", err
	}
	for _, name := range []string{"go.mod", "go.sum"} {
		b, err := os.ReadFile(filepath.Join(repo, name))
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(copyRoot, name), b, 0644); err != nil {
			return "", err
		}
	}
	for _, name := range []string{"cmd", "internal", "task"} {
		if out, err := exec.Command("cp", "-a", filepath.Join(repo, name), copyRoot).CombinedOutput(); err != nil {
			return "", fmt.Errorf("copy %s: %w\n%s", name, err, out)
		}
	}
	runnerPath := filepath.Join(copyRoot, "internal", "runner", "runner.go")
	b, err := os.ReadFile(runnerPath)
	if err != nil {
		return "", err
	}
	s := string(b)
	replacements := [][2]string{
		{"resolve.NewGoScanResolver(dir, resolve.BuildConfig{})", "resolve.NewGoScanResolver(dir, resolve.BuildConfig{Tags: []string{\"task\"}})"},
		{"minigo.WithWorkingDir(dir),\n\t\tminigo.WithOutput(&scriptOutput),", "minigo.WithWorkingDir(dir),\n\t\tminigo.WithOutput(&scriptOutput),\n\t\tminigo.WithBuildConfig(resolve.BuildConfig{Tags: []string{\"task\"}}),"},
	}
	for _, repl := range replacements {
		if !strings.Contains(s, repl[0]) {
			return "", fmt.Errorf("tagged spike patch input missing: %s", repl[0])
		}
		s = strings.Replace(s, repl[0], repl[1], 1)
	}
	if err := os.WriteFile(runnerPath, []byte(s), 0644); err != nil {
		return "", err
	}
	out := filepath.Join(tmp, "zuru-tagged-spike-bin")
	if buildOut, err := buildZuru(copyRoot, out); err != nil {
		return "", fmt.Errorf("build tagged zuru spike: %w\n%s", err, buildOut)
	}
	return out, nil
}

func runGo(dir string, extraEnv []string, args ...string) commandResult {
	cmd, _ := runCommandFull(dir, extraEnv, "go", args...)
	return cmd
}

func runCommand(dir string, extraEnv []string, name string, args ...string) commandResult {
	cmd, _ := runCommandFull(dir, extraEnv, name, args...)
	return cmd
}

func runCommandFull(dir string, extraEnv []string, name string, args ...string) (commandResult, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), extraEnv...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			code = -1
		}
	}
	raw := out.String()
	prefix := ""
	if len(extraEnv) > 0 {
		prefix = strings.Join(extraEnv, " ") + " "
	}
	return commandResult{
		Command: prefix + name + " " + strings.Join(args, " "),
		Code:    code,
		Output:  compact(clean(raw)),
	}, raw
}

func parseEvents(raw string) []event {
	var out []event
	for _, line := range strings.Split(raw, "\n") {
		var ev event
		if json.Unmarshal([]byte(line), &ev) == nil && ev.Type != "" {
			out = append(out, ev)
		}
	}
	return out
}

func taskInfoNames(events []event) []string {
	var out []string
	for _, ev := range events {
		if ev.Type == "task.info" {
			if name, ok := ev.Data["name"].(string); ok {
				out = append(out, name)
			}
		}
	}
	return out
}

func commandStdoutText(events []event) []string {
	var out []string
	for _, ev := range events {
		if ev.Type == "cmd.stdout" {
			if text, ok := ev.Data["text"].(string); ok {
				out = append(out, text)
			}
		}
	}
	return out
}

func countEvents(events []event, typ, depName string) int {
	n := 0
	for _, ev := range events {
		if ev.Type != typ {
			continue
		}
		if depName == "" || ev.Data["dependency_task"] == depName || ev.Data["name"] == depName {
			n++
		}
	}
	return n
}

func countDependencyStarts(events []event, name string) int {
	n := 0
	for _, ev := range events {
		if ev.Type == "task.start" && ev.Data["name"] == name && ev.Data["origin"] == "dependency" {
			n++
		}
	}
	return n
}

func runEndTaskStartedCount(events []event) any {
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Type == "run.end" {
			return events[i].Data["task_started_count"]
		}
	}
	return nil
}

func hasPackageLoad(events []event, path string) bool {
	for _, ev := range events {
		if ev.Type == "load.package" && ev.Data["requested_import_path"] == path {
			return true
		}
	}
	return false
}

func removeMarkers(fixture string) {
	_ = os.Remove(filepath.Join(fixture, "worker-init.txt"))
	_ = os.Remove(filepath.Join(fixture, "worker", "worker-init.txt"))
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func write(root, name, src string) {
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		panic(err)
	}
	if err := os.WriteFile(path, []byte(src), 0644); err != nil {
		panic(err)
	}
}

func appendFile(path, src string) {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	if _, err := f.WriteString(src); err != nil {
		panic(err)
	}
}

func containsString(xs []string, want string) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}

func clean(s string) string {
	s = strings.ReplaceAll(s, "/home/ubuntu/repos/zuru", "$REPO")
	return strings.TrimSpace(s)
}

func compact(s string) string {
	if len(s) > 1600 {
		return s[:1600] + "..."
	}
	return s
}
