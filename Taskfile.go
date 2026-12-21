//go:build task

package main

import (
	"fmt"
	"os"

	"github.com/podhmo/zuru/task"
)

// Default runs the repository validation suite.
func Default() error {
	task.Deps(
		task.F(Test),
		task.F(Experiments),
		task.F(Examples),
	)
	return nil
}

// Test runs the root Go test suite.
func Test() error {
	return task.Run("go", "test", "./...")
}

// Experiments compiles every experiment module.
func Experiments() error {
	return task.Sh("set -eu; for mod in experiments/*/; do (cd \"$mod\" && go test ./...); done")
}

// Examples validates the examples and regenerates their HTML output.
func Examples() error {
	return task.Sh("sh scripts/examples-html.sh examples/_site")
}

// Release validates the repository and builds a current-platform zuru binary in dist/.
func Release(version string) error {
	if version == "" {
		return fmt.Errorf("version is required")
	}
	task.Deps(
		task.F(Test),
		task.F(Experiments),
		task.F(Examples),
	)
	if err := os.MkdirAll("dist", 0755); err != nil {
		return err
	}
	return task.Run("go", "build", "-trimpath", "-ldflags", fmt.Sprintf("-X main.version=%s", version), "-o", "dist/zuru", "./cmd/zuru")
}
