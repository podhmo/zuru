package main

import (
	"context"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	zuruevents "github.com/podhmo/zuru/internal/events"
)

type doctorCheck struct {
	Name    string `json:"check"`
	Status  string `json:"status"`
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
}

type runtimeImportScan struct {
	hostBound        []string
	sourceOnlyStdlib []string
	sourceOrExternal []string
}

var hostBoundRuntimePackages = map[string]bool{
	"bufio": true, "bytes": true, "context": true, "crypto/rand": true, "crypto/sha256": true,
	"encoding/base64": true, "encoding/csv": true, "encoding/hex": true, "encoding/json": true,
	"errors": true, "fmt": true, "hash/crc32": true, "html": true, "html/template": true,
	"image/color": true, "image/png": true, "internal/bytealg": true, "internal/godebug": true, "internal/race": true,
	"internal/reflectlite": true, "internal/stringslite": true, "internal/testenv": true,
	"io": true, "maps": true, "math": true, "math/rand": true,
	"net": true, "net/netip": true, "os": true, "os/exec": true, "path": true, "path/filepath": true,
	"reflect": true, "regexp": true, "runtime": true, "slices": true, "sort": true, "strconv": true,
	"strings": true, "sync": true, "sync/atomic": true, "syscall": true, "text/template": true,
	"time": true, "unicode": true, "unicode/utf8": true, "unsafe": true,
	"github.com/podhmo/minigo": true, "github.com/podhmo/minigo/host": true,
	"github.com/podhmo/minigo/inspect": true, "github.com/podhmo/minigo/pkg/importmanager": true,
	"github.com/podhmo/minigo/resolve": true,
}

func scanRuntimeImports(files []string) (runtimeImportScan, error) {
	scan := runtimeImportScan{}
	seen := map[string]bool{}
	for _, file := range files {
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			return runtimeImportScan{}, err
		}
		for _, imp := range parsed.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			if err != nil || seen[path] {
				continue
			}
			seen[path] = true
			if hostBoundRuntimePackages[path] || path == "task" || path == "github.com/podhmo/zuru/task" {
				scan.hostBound = append(scan.hostBound, path)
				continue
			}
			if isStdlibImportPath(path) {
				scan.sourceOnlyStdlib = append(scan.sourceOnlyStdlib, path)
			} else {
				scan.sourceOrExternal = append(scan.sourceOrExternal, path)
			}
		}
	}
	sort.Strings(scan.hostBound)
	sort.Strings(scan.sourceOnlyStdlib)
	sort.Strings(scan.sourceOrExternal)
	return scan, nil
}

func isStdlibImportPath(path string) bool {
	first, _, _ := strings.Cut(path, "/")
	return !strings.Contains(first, ".")
}

func runDoctor(ctx context.Context, emitter *zuruevents.Emitter, files []string) int {
	absFiles := make([]string, 0, len(files))
	for _, file := range files {
		abs, err := filepath.Abs(file)
		if err != nil {
			emitter.Emit("error", zuruevents.ErrorData("usage", file, err))
			return 2
		}
		absFiles = append(absFiles, abs)
	}
	checks := doctorInspect(ctx, absFiles)
	failed := false
	for _, check := range checks {
		if check.Status == "error" {
			failed = true
		}
		emitter.Emit("doctor.check", map[string]any{
			"check":   check.Name,
			"status":  check.Status,
			"message": check.Message,
			"hint":    check.Hint,
		})
	}
	if failed {
		return 1
	}
	return 0
}

func doctorInspect(ctx context.Context, files []string) []doctorCheck {
	checks := []doctorCheck{}
	file := files[0]
	src, err := os.ReadFile(file)
	if err != nil {
		return append(checks, doctorCheck{Name: "taskfile", Status: "error", Message: err.Error(), Hint: "run zuru init to create a starter Taskfile.go"})
	}
	checks = append(checks, doctorCheck{Name: "taskfile", Status: "ok", Message: file + " exists"})
	if strings.Contains(string(src), "//go:build task") {
		checks = append(checks, doctorCheck{Name: "build_tag", Status: "ok", Message: "Taskfile is excluded from normal Go builds"})
	} else {
		checks = append(checks, doctorCheck{Name: "build_tag", Status: "warn", Message: "Taskfile does not declare //go:build task", Hint: "add //go:build task so application builds do not include task code"})
	}

	goPath, goErr := exec.LookPath("go")
	if goErr != nil {
		checks = append(checks, doctorCheck{
			Name:    "go_toolchain",
			Status:  "warn",
			Message: "go command not found",
			Hint:    "install Go for editor support, Go tests, and GOROOT discovery; host-bound-only zuru tasks can run without it",
		})
	} else {
		checks = append(checks, doctorCheck{Name: "go_toolchain", Status: "ok", Message: "go command found at " + goPath})
	}

	if scan, err := scanRuntimeImports(files); err != nil {
		checks = append(checks, doctorCheck{Name: "runtime_source_inputs", Status: "warn", Message: "cannot scan Taskfile imports", Hint: err.Error()})
	} else if len(scan.sourceOnlyStdlib) == 0 && len(scan.sourceOrExternal) == 0 {
		checks = append(checks, doctorCheck{Name: "runtime_source_inputs", Status: "ok", Message: "declared imports are host-bound", Hint: "these imports do not need Go source artifacts; commands run by the task may still require Go or other executables"})
	} else {
		parts := []string{}
		if len(scan.sourceOnlyStdlib) != 0 {
			parts = append(parts, "source-only stdlib: "+strings.Join(scan.sourceOnlyStdlib, ", "))
		}
		if len(scan.sourceOrExternal) != 0 {
			parts = append(parts, "module/local source: "+strings.Join(scan.sourceOrExternal, ", "))
		}
		checks = append(checks, doctorCheck{
			Name:    "runtime_source_inputs",
			Status:  "warn",
			Message: "runtime may need source artifacts for imports (" + strings.Join(parts, "; ") + ")",
			Hint:    "without Go, source-only stdlib imports need a readable GOROOT; external module source must be local or already in the module cache; zuru does not download modules",
		})
	}

	modFile := findGoMod(filepath.Dir(file))
	if modFile == "" {
		checks = append(checks,
			doctorCheck{Name: "module", Status: "warn", Message: "no go.mod found", Hint: "zuru can run module-less files, but editor and type-check support need a Go module"},
			doctorCheck{Name: "zuru_dependency", Status: "warn", Message: "cannot inspect zuru dependency without go.mod", Hint: "require github.com/podhmo/zuru in the Taskfile module for editor support"},
			doctorCheck{Name: "named_file_smoke", Status: "warn", Message: "go test named-file smoke check needs a Go module", Hint: "inside a module run: go test -run ^$ " + filepath.Base(file)},
		)
		return checks
	}
	checks = append(checks, doctorCheck{Name: "module", Status: "ok", Message: modFile})
	modSrc, err := os.ReadFile(modFile)
	if err == nil && strings.Contains(string(modSrc), "github.com/podhmo/zuru") {
		checks = append(checks, doctorCheck{Name: "zuru_dependency", Status: "ok", Message: "module mentions github.com/podhmo/zuru"})
	} else {
		checks = append(checks, doctorCheck{Name: "zuru_dependency", Status: "warn", Message: "module does not require github.com/podhmo/zuru", Hint: "add github.com/podhmo/zuru for editor/type-check support; zuru runtime host-binds the task package"})
	}

	checks = append(checks, doctorCheck{
		Name:    "build_tags_tooling",
		Status:  "ok",
		Message: "use -tags task or GOFLAGS=-tags=task for whole-package Go tooling",
		Hint:    "put pure helper tests in a //go:build task test file; test task intrinsics through zuru record/replay instead of go test",
	})

	if goErr != nil {
		checks = append(checks, doctorCheck{Name: "named_file_smoke", Status: "warn", Message: "go test named-file smoke check skipped", Hint: "install Go and run: go test -run ^$ " + filepath.Base(file)})
	} else {
		smokeCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(smokeCtx, "go", "test", "-run", "^$", filepath.Base(file))
		cmd.Dir = filepath.Dir(file)
		out, err := cmd.CombinedOutput()
		if err != nil {
			checks = append(checks, doctorCheck{Name: "named_file_smoke", Status: "warn", Message: "go test " + filepath.Base(file) + " failed", Hint: compactOutput(string(out))})
		} else {
			checks = append(checks, doctorCheck{Name: "named_file_smoke", Status: "ok", Message: "go test " + filepath.Base(file) + " passed"})
		}
	}
	return checks
}

func runInit(emitter *zuruevents.Emitter, file string) int {
	abs, err := filepath.Abs(file)
	if err != nil {
		emitter.Emit("error", zuruevents.ErrorData("usage", file, err))
		return 2
	}
	if _, err := os.Stat(abs); err == nil {
		err := fmt.Errorf("%s already exists", abs)
		emitter.Emit("error", zuruevents.ErrorData("usage", file, err))
		return 2
	} else if !os.IsNotExist(err) {
		emitter.Emit("error", zuruevents.ErrorData("usage", file, err))
		return 2
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0755); err != nil {
		emitter.Emit("error", zuruevents.ErrorData("effect", file, err))
		return 1
	}
	src := `//go:build task

package main

import "github.com/podhmo/zuru/task"

// Default runs the example pipeline.
func Default() error {
	task.Deps(Lint, Build)
	task.Log("pipeline done")
	return nil
}

// Lint is an example dependency task.
func Lint() error {
	// Replace this with a real command, for example:
	// return task.Run("go", "vet", "./...")
	task.Log("lint")
	return nil
}

// Build is an example dependency task.
func Build() error {
	// Replace this with a real command, for example:
	// return task.Run("go", "build", "./...")
	task.Log("build")
	return nil
}

// Compile shows a dependency invocation with an argument.
func Compile(target string) error {
	task.Log("compile", target)
	return nil
}

// All composes parameterized tasks.
func All() error {
	task.Deps(
		task.F(Compile, "api"),
		task.F(Compile, "worker"),
	)
	return nil
}

// Deploy shows typed CLI parameters.
// Try: zuru run 'Deploy:prod,3,true'
// Or:  zuru run --task-json '{"name":"Deploy","params":{"env":"prod","replicas":3,"dryRun":true}}'
func Deploy(env string, replicas int, dryRun bool) error {
	task.Log("deploy", env, replicas, dryRun)
	return nil
}
`
	if err := os.WriteFile(abs, []byte(src), 0644); err != nil {
		emitter.Emit("error", zuruevents.ErrorData("effect", file, err))
		return 1
	}
	emitter.Emit("init.result", map[string]any{
		"file":   abs,
		"status": "created",
		"next": []string{
			"zuru doctor -f " + abs,
			"require github.com/podhmo/zuru in the module for editor/type-check support",
			"use -tags task or GOFLAGS=-tags=task for whole-package Go tooling",
		},
	})
	return 0
}

func findGoMod(dir string) string {
	for {
		path := filepath.Join(dir, "go.mod")
		if _, err := os.Stat(path); err == nil {
			return path
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func compactOutput(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 500 {
		return s[:500] + "..."
	}
	return s
}
