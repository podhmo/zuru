//go:build task

package main

import (
	"fmt"
	"os"

	"github.com/podhmo/zuru/task"
)

// TaskError intentionally returns an error from the task body.
func TaskError() error {
	return fmt.Errorf("intentional task failure")
}

// CommandError intentionally returns a failing subprocess.
func CommandError() error {
	return task.Sh("printf 'intentional command failure\\n' >&2; exit 7")
}

// DependencyError shows dependency failure while a sibling drains.
func DependencyError() error {
	task.Deps(FailingDependency, SlowDependency)
	return nil
}

// FailingDependency fails immediately.
func FailingDependency() error {
	return fmt.Errorf("intentional dependency failure")
}

// SlowDependency stays alive long enough to show graceful drain behavior.
func SlowDependency() error {
	if err := task.Sh("sleep 0.2; printf 'slow sibling finished\\n'"); err != nil {
		return err
	}
	task.Log("slow sibling completed")
	return nil
}

// ExitError intentionally requests interpreter process termination.
func ExitError() error {
	os.Exit(0)
	return nil
}

// CycleA participates in an intentional dependency cycle.
func CycleA() error {
	task.Deps(CycleB)
	return nil
}

// CycleB participates in an intentional dependency cycle.
func CycleB() error {
	task.Deps(CycleA)
	return nil
}
