package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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

func runDoctor(ctx context.Context, emitter *zuruevents.Emitter, file string) int {
	abs, err := filepath.Abs(file)
	if err != nil {
		emitter.Emit("error", zuruevents.ErrorData("usage", file, err))
		return 2
	}
	checks := doctorInspect(ctx, abs)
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

func doctorInspect(ctx context.Context, file string) []doctorCheck {
	checks := []doctorCheck{}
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
			Hint:    "zuru list/run can use host-bound packages without Go; editor support and Go tests need Go tooling, and source-only stdlib imports need a readable GOROOT",
		})
	} else {
		checks = append(checks, doctorCheck{Name: "go_toolchain", Status: "ok", Message: "go command found at " + goPath})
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
