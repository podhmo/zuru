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
	"sync"

	"github.com/podhmo/minigo"
	"github.com/podhmo/minigo/resolve"
)

type contextKey string

const runContextKey contextKey = "zuru-run"

type loadEvent struct {
	Op        string   `json:"op"`
	Path      string   `json:"path"`
	FromDir   string   `json:"from_dir,omitempty"`
	Files     []string `json:"files,omitempty"`
	RunMarker bool     `json:"run_marker"`
}

type outcome struct {
	Scenario           string      `json:"scenario"`
	OK                 bool        `json:"ok"`
	Error              string      `json:"error,omitempty"`
	BoundFmt           bool        `json:"bound_fmt"`
	BoundOS            bool        `json:"bound_os"`
	UserStaticImports  []string    `json:"user_static_imports,omitempty"`
	HostBoundImports   []string    `json:"host_bound_imports,omitempty"`
	Events             []loadEvent `json:"events,omitempty"`
	IOFSClass          string      `json:"iofs_class,omitempty"`
	LazyContextMarker  bool        `json:"lazy_context_marker"`
	EntryContextMarker bool        `json:"entry_context_marker"`
	Unexpected         string      `json:"unexpected,omitempty"`
}

type tracingResolver struct {
	inner  *resolve.GoScanResolver
	base   string
	mu     sync.Mutex
	events []loadEvent
}

func (r *tracingResolver) Locate(ctx context.Context, fromDir, importPath string) (*resolve.PackageMeta, error) {
	meta, err := r.inner.Locate(ctx, fromDir, importPath)
	e := loadEvent{Op: "locate", Path: importPath, FromDir: r.rel(fromDir), RunMarker: ctx.Value(runContextKey) != nil}
	if err == nil {
		e.Files = r.relAll(meta.GoFiles)
	}
	r.mu.Lock()
	r.events = append(r.events, e)
	r.mu.Unlock()
	return meta, err
}

func (r *tracingResolver) LocateDir(ctx context.Context, dir string) (*resolve.PackageMeta, error) {
	meta, err := r.inner.LocateDir(ctx, dir)
	e := loadEvent{Op: "locate_dir", Path: r.rel(dir), RunMarker: ctx.Value(runContextKey) != nil}
	if err == nil {
		e.Files = r.relAll(meta.GoFiles)
	}
	r.mu.Lock()
	r.events = append(r.events, e)
	r.mu.Unlock()
	return meta, err
}

func (r *tracingResolver) LocateFiles(ctx context.Context, files []string) (*resolve.PackageMeta, error) {
	meta, err := r.inner.LocateFiles(ctx, files)
	e := loadEvent{Op: "locate_files", Path: strings.Join(r.relAll(files), ","), RunMarker: ctx.Value(runContextKey) != nil}
	if err == nil {
		e.Files = r.relAll(meta.GoFiles)
	}
	r.mu.Lock()
	r.events = append(r.events, e)
	r.mu.Unlock()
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
	for _, p := range paths {
		out = append(out, r.rel(p))
	}
	return out
}

func (r *tracingResolver) snapshot() []loadEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]loadEvent(nil), r.events...)
}

func main() {
	results := []outcome{
		scenario(false),
		scenario(true),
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

func scenario(directIOFS bool) outcome {
	name := "host-internal-iofs"
	if directIOFS {
		name = "direct-iofs-cached-by-host-internal-use"
	}
	dir := writeFixture(directIOFS)
	inner, err := resolve.NewGoScanResolver(dir, resolve.BuildConfig{})
	must(err)
	tr := &tracingResolver{inner: inner, base: dir}
	e := minigo.NewEngine(dir, minigo.WithWorkingDir(dir), minigo.WithOutput(io.Discard)).WithResolver(tr)
	files := []string{filepath.Join(dir, "Taskfile.go")}

	bound := map[string]bool{}
	for _, path := range e.BoundPackages() {
		bound[path] = true
	}
	scanner, err := resolve.NewGoScanResolver(dir, resolve.BuildConfig{})
	must(err)
	closure, err := scanClosure(files, scanner, bound)
	must(err)

	ctx := context.WithValue(context.Background(), runContextKey, "run")
	_, runErr := e.RunFiles(ctx, files, "Task")
	events := tr.snapshot()
	o := outcome{
		Scenario:          name,
		OK:                runErr == nil,
		Error:             errorString(runErr),
		BoundFmt:          bound["fmt"],
		BoundOS:           bound["os"],
		UserStaticImports: closureList(closure, "user-source"),
		HostBoundImports:  closureList(closure, "host-bound"),
		Events:            events,
	}
	entry, lazy := contextMarkers(events)
	o.EntryContextMarker = entry
	o.LazyContextMarker = lazy
	o.IOFSClass = classifyIOFS(events, closure)
	expect(&o, runErr == nil, "fixture run failed: "+errorString(runErr))
	expect(&o, o.BoundFmt && o.BoundOS, "fmt/os were not visible in BoundPackages")
	expect(&o, !hasLocate(events, "fmt") && !hasLocate(events, "os"), "host-bound fmt/os reached the source resolver")
	expect(&o, contains(o.UserStaticImports, "fixture.test/classify/subpkg"), "static closure missed subpkg")
	expect(&o, contains(o.UserStaticImports, "fixture.test/classify/transitive"), "static closure missed transitive")
	expect(&o, entry, "entry resolver operation did not retain the run context")
	expect(&o, !lazy, "lazy import unexpectedly retained the run context")
	if directIOFS {
		expect(&o, contains(o.UserStaticImports, "io/fs"), "static closure missed direct io/fs import")
		expect(&o, o.IOFSClass == "user-usage-internal-trigger", "direct cached io/fs classification mismatch: "+o.IOFSClass)
	} else {
		expect(&o, !contains(o.UserStaticImports, "io/fs"), "static closure unexpectedly contained io/fs")
		expect(&o, o.IOFSClass == "host-internal-only", "host-internal io/fs classification mismatch: "+o.IOFSClass)
	}
	return o
}

func writeFixture(directIOFS bool) string {
	dir, err := os.MkdirTemp("", "zuru-load-classification-")
	must(err)
	iofsImport := ""
	iofsUse := ""
	if directIOFS {
		iofsImport = "\n\t\"io/fs\""
		iofsUse = "\n\t_ = fs.ValidPath(\"x\")"
	}
	task := fmt.Sprintf(`package main

import (
	"fmt"
	"os"%s
	"fixture.test/classify/subpkg"
)

func Task() {
	fmt.Println(subpkg.Value())
	_ = os.Getenv("ZURU_TEST")%s
}
`, iofsImport, iofsUse)
	files := map[string]string{
		"go.mod":                   "module fixture.test/classify\n\ngo 1.27.0\n",
		"Taskfile.go":              task,
		"subpkg/sub.go":            "package subpkg\n\nimport \"fixture.test/classify/transitive\"\n\nfunc Value() string { return transitive.Value() }\n",
		"transitive/transitive.go": "package transitive\n\nfunc Value() string { return \"ok\" }\n",
	}
	for name, src := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		must(os.MkdirAll(filepath.Dir(path), 0755))
		must(os.WriteFile(path, []byte(src), 0644))
	}
	return dir
}

func scanClosure(entryFiles []string, resolver *resolve.GoScanResolver, bound map[string]bool) (map[string]string, error) {
	out := map[string]string{}
	seenFiles := map[string]bool{}
	var scanFile func(string) error
	scanFile = func(file string) error {
		abs, err := filepath.Abs(file)
		if err != nil {
			return err
		}
		if seenFiles[abs] {
			return nil
		}
		seenFiles[abs] = true
		f, err := parser.ParseFile(token.NewFileSet(), abs, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imp := range f.Imports {
			path := strings.Trim(imp.Path.Value, "\"")
			if _, done := out[path]; done {
				continue
			}
			if bound[path] {
				out[path] = "host-bound"
				continue
			}
			out[path] = "user-source"
			meta, err := resolver.Locate(context.Background(), filepath.Dir(abs), path)
			if err != nil {
				// zuru must not fail the run merely because static classification
				// cannot resolve a potential import; keep it user-source/unknown.
				continue
			}
			for _, next := range meta.GoFiles {
				if err := scanFile(next); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for _, file := range entryFiles {
		if err := scanFile(file); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func closureList(closure map[string]string, class string) []string {
	var out []string
	for path, c := range closure {
		if c == class {
			out = append(out, path)
		}
	}
	return sorted(out)
}

func sorted(xs []string) []string {
	for i := 0; i < len(xs); i++ {
		for j := i + 1; j < len(xs); j++ {
			if xs[j] < xs[i] {
				xs[i], xs[j] = xs[j], xs[i]
			}
		}
	}
	return xs
}

func contextMarkers(events []loadEvent) (entry, lazy bool) {
	entry = true
	lazy = false
	for _, ev := range events {
		if ev.Op == "locate_files" || ev.Op == "locate_dir" {
			entry = entry && ev.RunMarker
		}
		if ev.Op == "locate" {
			lazy = lazy || ev.RunMarker
		}
	}
	return entry, lazy
}

func classifyIOFS(events []loadEvent, closure map[string]string) string {
	locate := false
	internalTrigger := false
	for _, ev := range events {
		if ev.Op == "locate" && ev.Path == "io/fs" {
			locate = true
			internalTrigger = internalTrigger || ev.FromDir == ""
		}
	}
	_, userUsage := closure["io/fs"]
	switch {
	case userUsage && internalTrigger:
		return "user-usage-internal-trigger"
	case userUsage && locate:
		return "user-source"
	case userUsage:
		return "user-static-only"
	case internalTrigger:
		return "host-internal-only"
	case locate:
		return "unknown-source-load"
	default:
		return "not-loaded"
	}
}

func hasLocate(events []loadEvent, path string) bool {
	for _, ev := range events {
		if ev.Op == "locate" && ev.Path == path {
			return true
		}
	}
	return false
}

func contains(xs []string, x string) bool {
	for _, item := range xs {
		if item == x {
			return true
		}
	}
	return false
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

func must(err error) {
	if err != nil {
		panic(err)
	}
}
