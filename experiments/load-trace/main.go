package main

import (
	"context"
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/podhmo/minigo"
	"github.com/podhmo/minigo/resolve"
)

type loadEvent struct {
	Op         string   `json:"op"`
	Path       string   `json:"path,omitempty"`
	FromDir    string   `json:"from_dir,omitempty"`
	InputFiles []string `json:"input_files,omitempty"`
	ImportPath string   `json:"import_path,omitempty"`
	Dir        string   `json:"dir,omitempty"`
	Files      []string `json:"files,omitempty"`
	Error      string   `json:"error,omitempty"`
}

type outcome struct {
	Scenario        string              `json:"scenario"`
	Mode            string              `json:"mode"`
	OK              bool                `json:"ok"`
	Error           string              `json:"error,omitempty"`
	HelperInit      bool                `json:"helper_init"`
	UnrelatedInit   bool                `json:"unrelated_init"`
	PackageFiles    []string            `json:"package_files,omitempty"`
	ResolverEvents  []loadEvent         `json:"resolver_events,omitempty"`
	DeclaredImports map[string][]string `json:"declared_imports,omitempty"`
	Unexpected      string              `json:"unexpected,omitempty"`
}

type tracingResolver struct {
	inner  *resolve.GoScanResolver
	base   string
	events []loadEvent
}

func (r *tracingResolver) Locate(ctx context.Context, fromDir, importPath string) (*resolve.PackageMeta, error) {
	meta, err := r.inner.Locate(ctx, fromDir, importPath)
	e := loadEvent{Op: "locate", Path: importPath, FromDir: r.rel(fromDir)}
	if err != nil {
		e.Error = err.Error()
	} else {
		e.ImportPath = meta.ImportPath
		e.Dir = r.rel(meta.Dir)
		e.Files = r.relAll(meta.GoFiles)
	}
	r.events = append(r.events, e)
	return meta, err
}

func (r *tracingResolver) LocateDir(ctx context.Context, dir string) (*resolve.PackageMeta, error) {
	meta, err := r.inner.LocateDir(ctx, dir)
	e := loadEvent{Op: "locate_dir", Path: r.rel(dir)}
	if err != nil {
		e.Error = err.Error()
	} else {
		e.ImportPath = meta.ImportPath
		e.Dir = r.rel(meta.Dir)
		e.Files = r.relAll(meta.GoFiles)
	}
	r.events = append(r.events, e)
	return meta, err
}

func (r *tracingResolver) LocateFiles(ctx context.Context, files []string) (*resolve.PackageMeta, error) {
	meta, err := r.inner.LocateFiles(ctx, files)
	e := loadEvent{Op: "locate_files", InputFiles: r.relAll(files)}
	if err != nil {
		e.Error = err.Error()
	} else {
		e.ImportPath = meta.ImportPath
		e.Dir = r.rel(meta.Dir)
		e.Files = r.relAll(meta.GoFiles)
	}
	r.events = append(r.events, e)
	return meta, err
}

func (r *tracingResolver) rel(path string) string {
	if path == "" {
		return ""
	}
	if rel, err := filepath.Rel(r.base, path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(path)
}

func (r *tracingResolver) relAll(paths []string) []string {
	out := make([]string, 0, len(paths))
	for _, path := range paths {
		out = append(out, r.rel(path))
	}
	return out
}

func main() {
	var results []outcome
	results = append(results, explicitMultiScenario())
	results = append(results, explicitAllScenario())
	results = append(results, explicitSingleScenario())
	results = append(results, dirScopeScenario())
	results = append(results, lazyImportScenario())
	results = append(results, sharedHostInternalScenario())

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

func explicitMultiScenario() outcome {
	dir := writeFixture("explicit-multi", fixtureFiles(false))
	tr, e := newTracedEngine(dir)
	files := []string{filepath.Join(dir, "Taskfile.go"), filepath.Join(dir, "task_helpers.go")}
	_, err := e.RunFiles(context.Background(), files, "Task")
	r := outcome{
		Scenario:       "explicit-file-set",
		Mode:           "runfiles-two-files",
		OK:             err == nil,
		Error:          cleanError(err),
		HelperInit:     exists(filepath.Join(dir, "helper-init-ran")),
		UnrelatedInit:  exists(filepath.Join(dir, "unrelated-init-ran")),
		ResolverEvents: tr.events,
	}
	r.DeclaredImports = scanImports(files)
	expect(&r, r.OK, "explicit two-file run failed: "+r.Error)
	expect(&r, r.HelperInit, "listed helper init did not run")
	expect(&r, !r.UnrelatedInit, "unlisted sibling init ran")
	expect(&r, len(eventsOf(r, "locate_files")) == 1, "explicit multi-file run did not use LocateFiles")
	expect(&r, eventFiles(r, "locate_files") == "Taskfile.go,task_helpers.go", "LocateFiles files mismatch: "+eventFiles(r, "locate_files"))
	expect(&r, hasLocate(r, "fixture.test/trace/subpkg"), "source import was not traced")
	expect(&r, hasLocate(r, "fixture.test/trace/transitive"), "transitive source import was not traced")
	expect(&r, locateFromDir(r, "fixture.test/trace/transitive") == "subpkg", "transitive source import had wrong importer dir: "+locateFromDir(r, "fixture.test/trace/transitive"))
	expect(&r, !hasLocate(r, "fmt"), "host-bound fmt unexpectedly reached the source resolver")
	expect(&r, hasLocate(r, "io/fs") && locateFromDir(r, "io/fs") == "", "os host binding did not trigger the internal io/fs source load")
	expect(&r, !strings.Contains(eventFiles(r, "locate_files"), "unrelated.go"), "LocateFiles included the unlisted sibling")
	return r
}

func explicitAllScenario() outcome {
	dir := writeFixture("explicit-all", fixtureFiles(false))
	tr, e := newTracedEngine(dir)
	files := []string{
		filepath.Join(dir, "Taskfile.go"),
		filepath.Join(dir, "task_helpers.go"),
		filepath.Join(dir, "unrelated.go"),
	}
	_, err := e.RunFiles(context.Background(), files, "Task")
	r := outcome{
		Scenario:       "explicit-file-set-with-unrelated",
		Mode:           "runfiles-three-files",
		OK:             err == nil,
		Error:          cleanError(err),
		HelperInit:     exists(filepath.Join(dir, "helper-init-ran")),
		UnrelatedInit:  exists(filepath.Join(dir, "unrelated-init-ran")),
		ResolverEvents: tr.events,
	}
	r.DeclaredImports = scanImports(files)
	expect(&r, r.OK, "explicit three-file run failed: "+r.Error)
	expect(&r, r.UnrelatedInit, "explicitly listed unrelated init did not run")
	expect(&r, strings.Contains(eventFiles(r, "locate_files"), "unrelated.go"), "trace omitted an explicitly listed file")
	return r
}

func explicitSingleScenario() outcome {
	dir := writeFixture("explicit-single", fixtureFiles(true))
	tr, e := newTracedEngine(dir)
	files := []string{filepath.Join(dir, "Taskfile.go")}
	_, err := e.RunFiles(context.Background(), files, "Task")
	r := outcome{
		Scenario:       "explicit-single-file",
		Mode:           "runfiles-one-file",
		OK:             err == nil,
		Error:          cleanError(err),
		HelperInit:     exists(filepath.Join(dir, "helper-init-ran")),
		UnrelatedInit:  exists(filepath.Join(dir, "unrelated-init-ran")),
		ResolverEvents: tr.events,
	}
	r.DeclaredImports = scanImports(files)
	expect(&r, r.OK, "explicit single-file run failed: "+r.Error)
	expect(&r, len(eventsOf(r, "locate_files")) == 0, "single-file run unexpectedly used LocateFiles")
	expect(&r, len(eventsOf(r, "locate_dir")) == 1, "single-file run did not use LocateDir")
	expect(&r, eventFiles(r, "locate_dir") == "Taskfile.go", "LocateDir files mismatch: "+eventFiles(r, "locate_dir"))
	return r
}

func dirScopeScenario() outcome {
	dir := writeFixture("dirscope", fixtureFiles(false))
	tr, e := newTracedEngine(dir)
	pkg, err := e.LoadDirScope(context.Background(), filepath.Join(dir, "Taskfile.go"))
	if err == nil {
		_, err = e.Call(context.Background(), pkg, "Task")
	}
	r := outcome{
		Scenario:       "dirscope-auto-sibling",
		Mode:           "loaddirscope",
		OK:             err == nil,
		Error:          cleanError(err),
		HelperInit:     exists(filepath.Join(dir, "helper-init-ran")),
		UnrelatedInit:  exists(filepath.Join(dir, "unrelated-init-ran")),
		ResolverEvents: tr.events,
	}
	if pkg != nil {
		r.PackageFiles = tr.relAll(pkg.GoFiles)
	}
	if pkg != nil {
		r.DeclaredImports = scanImports(pkg.GoFiles)
	}
	expect(&r, r.OK, "dirscope run failed: "+r.Error)
	expect(&r, r.UnrelatedInit, "automatic sibling init did not run")
	expect(&r, len(eventsOf(r, "locate_files")) == 0 && len(eventsOf(r, "locate_dir")) == 0, "LoadDirScope unexpectedly reached the resolver for its entry file set")
	expect(&r, strings.Contains(strings.Join(r.PackageFiles, ","), "unrelated.go"), "returned package metadata omitted unrelated.go")
	expect(&r, hasLocate(r, "fixture.test/trace/subpkg"), "source import was not traced in dirscope run")
	return r
}

func lazyImportScenario() outcome {
	files := fixtureFiles(true)
	files["Taskfile.go"] = `//go:build task

package main

import "fixture.test/trace/subpkg"

func Task() {}

func Unused() string { return subpkg.Value() }
`
	dir := writeFixture("lazy-import", files)
	tr, e := newTracedEngine(dir)
	_, err := e.RunFiles(context.Background(), []string{filepath.Join(dir, "Taskfile.go")}, "Task")
	r := outcome{
		Scenario:       "lazy-import-materialization",
		Mode:           "runfiles-one-file-unused-function",
		OK:             err == nil,
		Error:          cleanError(err),
		HelperInit:     exists(filepath.Join(dir, "helper-init-ran")),
		UnrelatedInit:  exists(filepath.Join(dir, "unrelated-init-ran")),
		ResolverEvents: tr.events,
	}
	r.DeclaredImports = scanImports([]string{filepath.Join(dir, "Taskfile.go")})
	expect(&r, r.OK, "lazy import run failed: "+r.Error)
	expect(&r, !hasLocate(r, "fixture.test/trace/subpkg"), "unused function import was materialized")
	expect(&r, hasDeclaredImport(r, "fixture.test/trace/subpkg"), "static import scan omitted the lazily unused import")
	return r
}

func sharedHostInternalScenario() outcome {
	files := fixtureFiles(false)
	files["Taskfile.go"] = `//go:build task

package main

import (
	"fmt"
	"io/fs"
	"fixture.test/trace/subpkg"
)

func Task() {
	helper()
	_ = fs.ModeDir
	fmt.Println(subpkg.Value())
}
`
	dir := writeFixture("shared-host-internal", files)
	tr, e := newTracedEngine(dir)
	inputs := []string{filepath.Join(dir, "Taskfile.go"), filepath.Join(dir, "task_helpers.go")}
	_, err := e.RunFiles(context.Background(), inputs, "Task")
	r := outcome{
		Scenario:       "shared-host-internal-import",
		Mode:           "runfiles-two-files-direct-iofs",
		OK:             err == nil,
		Error:          cleanError(err),
		HelperInit:     exists(filepath.Join(dir, "helper-init-ran")),
		UnrelatedInit:  exists(filepath.Join(dir, "unrelated-init-ran")),
		ResolverEvents: tr.events,
	}
	r.DeclaredImports = scanImports(inputs)
	expect(&r, r.OK, "shared host/internal import run failed: "+r.Error)
	expect(&r, hasDeclaredImport(r, "io/fs"), "static import scan omitted direct io/fs")
	expect(&r, countLocate(r, "io/fs") == 1, "io/fs was resolved more than once or not at all")
	expect(&r, locateFromDir(r, "io/fs") == "", "direct use of io/fs did not produce a separate user resolver hit: "+locateFromDir(r, "io/fs"))
	return r
}

func fixtureFiles(single bool) map[string]string {
	task := `//go:build task

package main

import (
	"fmt"
	"fixture.test/trace/subpkg"
)

func Task() {
	helper()
	fmt.Println(subpkg.Value())
}
`
	if single {
		task = `//go:build task

package main

import (
	"fmt"
	"fixture.test/trace/subpkg"
)

func Task() {
	fmt.Println(subpkg.Value())
}
`
	}
	return map[string]string{
		"Taskfile.go": task,
		"task_helpers.go": `//go:build task

package main

import "os"

var state string

func init() {
	state = "helper-init"
	_ = os.WriteFile("helper-init-ran", []byte("yes\n"), 0644)
}

func helper() string { return state }
`,
		"unrelated.go": `package main

import "os"

func init() {
	_ = os.WriteFile("unrelated-init-ran", []byte("yes\n"), 0644)
}

func UnusedApplicationEntrypoint() {}
`,
		"subpkg/sub.go": `package subpkg

import "fixture.test/trace/transitive"

func Value() string { return "subpkg+" + transitive.Value() }
`,
		"transitive/transitive.go": `package transitive

func Value() string { return "transitive" }
`,
	}
}

func newTracedEngine(dir string) (*tracingResolver, *minigo.Engine) {
	inner, err := resolve.NewGoScanResolver(dir, resolve.BuildConfig{})
	must(err)
	tr := &tracingResolver{inner: inner, base: dir}
	e := minigo.NewEngine(dir,
		minigo.WithWorkingDir(dir),
		minigo.WithOutput(io.Discard),
	).WithResolver(tr)
	return tr, e
}

func writeFixture(slug string, files map[string]string) string {
	dir, err := os.MkdirTemp("", "zuru-load-trace-"+slug+"-")
	must(err)
	files["go.mod"] = "module fixture.test/trace\n\ngo 1.27.0\n"
	for name, src := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		must(os.MkdirAll(filepath.Dir(path), 0755))
		must(os.WriteFile(path, []byte(src), 0644))
	}
	return dir
}

func eventsOf(r outcome, op string) []loadEvent {
	var out []loadEvent
	for _, e := range r.ResolverEvents {
		if e.Op == op {
			out = append(out, e)
		}
	}
	return out
}

func eventFiles(r outcome, op string) string {
	var files []string
	for _, e := range eventsOf(r, op) {
		files = append(files, e.Files...)
	}
	return strings.Join(files, ",")
}

func hasLocate(r outcome, path string) bool {
	for _, e := range r.ResolverEvents {
		if e.Op == "locate" && e.Path == path {
			return true
		}
	}
	return false
}

func scanImports(files []string) map[string][]string {
	out := map[string][]string{}
	fset := token.NewFileSet()
	for _, file := range files {
		f, err := parser.ParseFile(fset, file, nil, parser.ImportsOnly)
		if err != nil {
			continue
		}
		var imports []string
		for _, imp := range f.Imports {
			imports = append(imports, strings.Trim(imp.Path.Value, "\""))
		}
		out[filepath.Base(file)] = imports
	}
	return out
}

func hasDeclaredImport(r outcome, path string) bool {
	for _, imports := range r.DeclaredImports {
		if contains(imports, path) {
			return true
		}
	}
	return false
}

func countLocate(r outcome, path string) int {
	count := 0
	for _, e := range r.ResolverEvents {
		if e.Op == "locate" && e.Path == path {
			count++
		}
	}
	return count
}

func locateFromDir(r outcome, path string) string {
	for _, e := range r.ResolverEvents {
		if e.Op == "locate" && e.Path == path {
			return e.FromDir
		}
	}
	return "<missing>"
}

func contains(xs []string, x string) bool {
	for _, item := range xs {
		if item == x {
			return true
		}
	}
	return false
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func expect(r *outcome, ok bool, message string) {
	if !ok && r.Unexpected == "" {
		r.Unexpected = message
	}
}

func cleanError(err error) string {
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
